// Package ui serves a read-only web page that shows what kbridge manages in a cluster.
package ui

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"kbridge/internal/inventory"
	"kbridge/internal/probe"
	"kbridge/internal/topology"
)

const (
	// cacheTTL lets several open pages share one reading of the cluster.
	cacheTTL = 5 * time.Second
	// mapTTL is longer, because the map lists every pod of the cluster.
	mapTTL = 10 * time.Second
	// readTimeout bounds one reading, so that an unreachable cluster fails instead of hanging.
	readTimeout = 30 * time.Second
	// parallelLists bounds the kinds listed at once, to spare the API server.
	parallelLists = 4
	// logoSource holds one SVG file per product, named as kbridge names its providers. The browser loads them, not kbridge.
	logoSource = "https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/svg/"
)

//go:embed assets
var embedded embed.FS

// snapshot is one reading of the cluster.
type snapshot struct {
	kinds   []inventory.Kind
	configs []inventory.ProviderConfig
	view    overview
	managed []topology.Managed
}

// Options configures the interface.
type Options struct {
	// LocalOnly answers only the requests addressed to a loopback name, so that no web site can reach the interface
	// through a DNS name that resolves to this machine.
	LocalOnly bool
	// Logos lets the page load the logo of each provider from a public CDN.
	Logos bool
	// Map adds the map of the cluster, which reads the workloads, the volumes and the ingresses, not only what kbridge manages.
	Map bool
	// Probe measures the routes of the map: each gets a GET request at most every minute, while somebody looks at the map.
	Probe bool
}

// server answers the requests of the page from the cluster.
type server struct {
	cluster client.Reader
	now     func() time.Time
	opts    Options
	// measure asks the routes whether they answer, or is nil.
	measure func([]topology.Target) map[string]topology.Probe

	mu   sync.Mutex
	last *snapshot

	mapMu   sync.Mutex
	lastMap *mapView
}

// Handler serves the page and the JSON it reads.
func Handler(cluster client.Reader, opts Options) http.Handler {
	s := &server{cluster: cluster, now: time.Now, opts: opts}
	if opts.Map && opts.Probe {
		s.measure = probe.New().Measure
	}
	return newHandler(s)
}

// newHandler routes the requests; only GET and HEAD exist, because the interface changes nothing.
func newHandler(s *server) http.Handler {
	assets, err := fs.Sub(embedded, "assets")
	if err != nil {
		panic(err) // The directory is part of the binary.
	}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(assets))
	mux.HandleFunc("GET /api/overview", s.overview)
	mux.HandleFunc("GET /api/resource", s.resource)
	if s.opts.Map {
		mux.HandleFunc("GET /api/map", s.topology)
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	return protect(mux, s.opts)
}

// protect sets the security headers and, with LocalOnly, rejects the names that are not of this machine.
func protect(next http.Handler, opts Options) http.Handler {
	images := "'self'"
	if opts.Logos {
		images += " " + logoSource
	}
	policy := "default-src 'none'; script-src 'self'; style-src 'self'; img-src " + images +
		"; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", policy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		if opts.LocalOnly && !loopbackHost(r.Host) {
			http.Error(w, "this interface only answers on a loopback address", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// loopbackHost reports whether a Host header names this machine.
func loopbackHost(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

// overview answers with every ProviderConfig and managed resource.
func (s *server) overview(w http.ResponseWriter, r *http.Request) {
	snap, err := s.read(r.Context())
	if err != nil {
		fail(w, r, http.StatusBadGateway, err.Error())
		return
	}
	reply(w, r, http.StatusOK, snap.view)
}

// resource answers with one managed resource. It looks the kind up among those of kbridge, so no other object can be read.
func (s *server) resource(w http.ResponseWriter, r *http.Request) {
	snap, err := s.read(r.Context())
	if err != nil {
		fail(w, r, http.StatusBadGateway, err.Error())
		return
	}
	q := r.URL.Query()
	i := slices.IndexFunc(snap.kinds, func(k inventory.Kind) bool {
		return k.GVK.Group == q.Get("group") && k.GVK.Kind == q.Get("kind")
	})
	if i < 0 || q.Get("namespace") == "" || q.Get("name") == "" {
		fail(w, r, http.StatusNotFound, "no such managed resource")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), readTimeout)
	defer cancel()
	var u unstructured.Unstructured
	u.SetGroupVersionKind(snap.kinds[i].GVK)
	err = s.cluster.Get(ctx, client.ObjectKey{Namespace: q.Get("namespace"), Name: q.Get("name")}, &u)
	switch {
	case apierrors.IsNotFound(err):
		fail(w, r, http.StatusNotFound, "this resource no longer exists")
	case err != nil:
		fail(w, r, http.StatusBadGateway, err.Error())
	default:
		reply(w, r, http.StatusOK, newDetailView(snap.kinds[i].Provider, u))
	}
}

// read returns a recent reading of the cluster. The lock makes simultaneous requests wait for the same one.
func (s *server) read(ctx context.Context) (*snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last != nil && s.now().Sub(s.last.view.GeneratedAt) < cacheTTL {
		return s.last, nil
	}
	// The reading serves the other requests too, so it outlives the one that started it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readTimeout)
	defer cancel()
	kinds, err := inventory.Kinds(ctx, s.cluster)
	if err != nil {
		return nil, err
	}
	view := overview{ProviderConfigs: []providerConfigView{}, Resources: []resourceView{}, Errors: []string{}, Map: s.opts.Map}
	configs, err := inventory.ProviderConfigs(ctx, s.cluster)
	if err != nil {
		view.Errors = append(view.Errors, err.Error())
	}
	for _, pc := range configs {
		view.ProviderConfigs = append(view.ProviderConfigs, newProviderConfigView(pc))
	}
	view.Categories = categories(kinds, configs)
	managed := s.list(ctx, kinds, &view)
	if s.opts.Logos {
		view.LogoSource = logoSource
	}
	view.GeneratedAt = s.now()
	s.last = &snapshot{kinds: kinds, configs: configs, view: view, managed: managed}
	return s.last, nil
}

// list adds the resources of every kind; a kind that cannot be read is reported and hides no other. It returns what the
// map needs to know about them.
func (s *server) list(ctx context.Context, kinds []inventory.Kind, view *overview) []topology.Managed {
	type result struct {
		items []unstructured.Unstructured
		err   error
	}
	results := make([]result, len(kinds))
	slots := make(chan struct{}, parallelLists)
	var wg sync.WaitGroup
	for i, k := range kinds {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			results[i].items, results[i].err = inventory.Resources(ctx, s.cluster, k, "")
		})
	}
	wg.Wait()
	var managed []topology.Managed
	for i, res := range results {
		if res.err != nil {
			view.Errors = append(view.Errors, res.err.Error())
		}
		for _, u := range res.items {
			r := newResourceView(kinds[i].Provider, u)
			view.Resources = append(view.Resources, r)
			managed = append(managed, newManaged(r, u))
		}
	}
	return managed
}

// fail answers with an error that the page shows.
func fail(w http.ResponseWriter, r *http.Request, code int, message string) {
	reply(w, r, code, map[string]string{"error": message})
}

// reply writes a JSON answer.
func reply(w http.ResponseWriter, r *http.Request, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.DebugContext(r.Context(), "the answer was not sent", "error", err)
	}
}
