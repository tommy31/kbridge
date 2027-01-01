package loadtest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"time"
)

// FakeConfig sets the behaviour of the fake provider API.
type FakeConfig struct {
	// Latency is the time each admitted request waits before it is answered.
	Latency time.Duration
	// QuotaRPS answers 429 with Retry-After to the requests above this count in one second; zero disables the quota.
	QuotaRPS int
	// ErrorRate is the fraction of admitted requests answered 503, drawn from a generator seeded with Seed.
	ErrorRate float64
	// Seed seeds the draws of ErrorRate.
	Seed uint64
}

// Validate rejects the settings that the fake API cannot honour.
func (c FakeConfig) Validate() error {
	switch {
	case c.Latency < 0:
		return errors.New("latency must not be negative")
	case c.QuotaRPS < 0:
		return errors.New("quota must not be negative")
	case c.ErrorRate < 0 || c.ErrorRate >= 1:
		return fmt.Errorf("error rate must be in [0, 1), got %v", c.ErrorRate)
	}
	return nil
}

// item is one object of the fake API.
type item struct {
	id, name string
	size     int
	lastRead time.Time
}

// wireItem is the JSON form of an item.
type wireItem struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	Size int    `json:"size"`
}

// apiError is the JSON body of a refused request.
type apiError struct {
	Message string `json:"message"`
}

// FakeAPI is an in-memory REST API for the Item kind, served over TLS. It is safe for concurrent use.
type FakeAPI struct {
	cfg   FakeConfig
	srv   *httptest.Server
	start time.Time

	mu       sync.Mutex
	items    map[string]*item
	nextID   int
	rng      *rand.Rand
	quotaSec int
	quotaN   int
	requests int64
	// series counts the requests received in each second since start.
	series   []int64
	byMethod map[string]int64
	byStatus map[int]int64
}

// NewFakeAPI starts the API with cfg and returns it; Close stops it.
func NewFakeAPI(cfg FakeConfig) (*FakeAPI, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	f := &FakeAPI{
		cfg:   cfg,
		start: time.Now(),
		items: map[string]*item{},
		// #nosec G404 -- seeded draws that inject failures; they are not a secret.
		rng:      rand.New(rand.NewPCG(cfg.Seed, 0x6b62726964676521)),
		quotaSec: -1,
		byMethod: map[string]int64{},
		byStatus: map[int]int64{},
	}
	f.srv = httptest.NewTLSServer(f)
	return f, nil
}

// Close stops the server.
func (f *FakeAPI) Close() { f.srv.Close() }

// URL returns the base address of the API, with the https scheme.
func (f *FakeAPI) URL() string { return f.srv.URL }

// Transport returns a transport that trusts the certificate of the API.
func (f *FakeAPI) Transport() http.RoundTripper { return f.srv.Client().Transport }

// Seed creates an object without a request, as an object that already exists outside kbridge, and returns its identifier.
func (f *FakeAPI) Seed(name string, size int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.createLocked(name, size)
}

// ServeHTTP admits the request against the quota, waits for the latency, injects the errors, then answers it.
func (f *FakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !f.admit(r.Method) {
		w.Header().Set("Retry-After", "1")
		f.respond(w, http.StatusTooManyRequests, apiError{Message: "quota exceeded"})
		return
	}
	if !f.delay(r.Context()) {
		f.respond(w, 499, nil)
		return
	}
	if f.failNow() {
		f.respond(w, http.StatusServiceUnavailable, apiError{Message: "injected failure"})
		return
	}
	status, body := f.apply(r)
	f.respond(w, status, body)
}

// second returns the index of the second of t since the API started.
func (f *FakeAPI) second(t time.Time) int {
	return max(int(t.Sub(f.start)/time.Second), 0)
}

// admit records a request that arrived and reports whether the quota lets it through.
func (f *FakeAPI) admit(method string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	sec := f.second(time.Now())
	f.requests++
	f.byMethod[method]++
	for len(f.series) <= sec {
		f.series = append(f.series, 0)
	}
	f.series[sec]++
	if sec != f.quotaSec {
		f.quotaSec, f.quotaN = sec, 0
	}
	if f.cfg.QuotaRPS > 0 && f.quotaN >= f.cfg.QuotaRPS {
		return false
	}
	f.quotaN++
	return true
}

// delay waits for the configured latency and reports false when the client gave up first.
func (f *FakeAPI) delay(ctx context.Context) bool {
	if f.cfg.Latency == 0 {
		return true
	}
	t := time.NewTimer(f.cfg.Latency)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// failNow draws whether the admitted request fails with an injected error.
func (f *FakeAPI) failNow() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rng.Float64() < f.cfg.ErrorRate
}

// respond counts the status and writes the body as JSON, when there is one.
func (f *FakeAPI) respond(w http.ResponseWriter, status int, body any) {
	f.mu.Lock()
	f.byStatus[status]++
	f.mu.Unlock()
	if body == nil {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// The encoder fails only when the client has gone, and then there is nobody left to answer.
	_ = json.NewEncoder(w).Encode(body)
}

// apply routes an admitted request to the handler of its path and method.
func (f *FakeAPI) apply(r *http.Request) (int, any) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if parts[0] != "items" {
		return http.StatusNotFound, apiError{Message: "unknown path " + r.URL.Path}
	}
	switch {
	case len(parts) == 1 && r.Method == http.MethodGet:
		return http.StatusOK, f.list()
	case len(parts) == 1 && r.Method == http.MethodPost:
		return f.create(r)
	case len(parts) == 2 && r.Method == http.MethodGet:
		return f.read(parts[1])
	case len(parts) == 2 && r.Method == http.MethodPatch:
		return f.update(parts[1], r)
	case len(parts) == 2 && r.Method == http.MethodDelete:
		return f.remove(parts[1])
	}
	return http.StatusMethodNotAllowed, apiError{Message: "method not allowed"}
}

// list returns the items sorted by identifier.
func (f *FakeAPI) list() any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]wireItem, 0, len(f.items))
	for _, id := range slices.Sorted(maps.Keys(f.items)) {
		it := f.items[id]
		out = append(out, wireItem{ID: it.id, Name: it.name, Size: it.size})
	}
	return out
}

// create stores the item of the request body and answers with its identifier.
func (f *FakeAPI) create(r *http.Request) (int, any) {
	var in wireItem
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return http.StatusBadRequest, apiError{Message: err.Error()}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.createLocked(in.Name, in.Size)
	return http.StatusCreated, wireItem{ID: id, Name: in.Name, Size: in.Size}
}

// createLocked stores a new item and returns its identifier; the caller holds the lock.
func (f *FakeAPI) createLocked(name string, size int) string {
	f.nextID++
	id := fmt.Sprintf("i-%06d", f.nextID)
	f.items[id] = &item{id: id, name: name, size: size}
	return id
}

// read answers with the item and records that it was read.
func (f *FakeAPI) read(id string) (int, any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	it, ok := f.items[id]
	if !ok {
		return http.StatusNotFound, apiError{Message: "item " + id + " not found"}
	}
	it.lastRead = time.Now()
	return http.StatusOK, wireItem{ID: it.id, Name: it.name, Size: it.size}
}

// update sets the size of the item from the request body.
func (f *FakeAPI) update(id string, r *http.Request) (int, any) {
	var in wireItem
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return http.StatusBadRequest, apiError{Message: err.Error()}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	it, ok := f.items[id]
	if !ok {
		return http.StatusNotFound, apiError{Message: "item " + id + " not found"}
	}
	it.size = in.Size
	return http.StatusOK, wireItem{ID: it.id, Name: it.name, Size: it.size}
}

// remove deletes the item and answers without a body.
func (f *FakeAPI) remove(id string) (int, any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.items[id]; !ok {
		return http.StatusNotFound, apiError{Message: "item " + id + " not found"}
	}
	delete(f.items, id)
	return http.StatusNoContent, nil
}

// Stats is a copy of the request counters and the live objects of the fake API.
type Stats struct {
	Requests    int64
	ByMethod    map[string]int64
	ByStatus    map[int]int64
	LiveObjects int
}

// Stats returns a copy of the counters.
func (f *FakeAPI) Stats() Stats {
	f.mu.Lock()
	defer f.mu.Unlock()
	return Stats{
		Requests:    f.requests,
		ByMethod:    maps.Clone(f.byMethod),
		ByStatus:    maps.Clone(f.byStatus),
		LiveObjects: len(f.items),
	}
}
