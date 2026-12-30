package ui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"kbridge/internal/inventory"
)

const (
	recordGroup = "dns.unifi.kbridge.io"
	bucketGroup = "s3.aws.kbridge.io"
)

// crd returns the CRD of a managed resource kind.
func crd(provider, group, kind string) *apiextv1.CustomResourceDefinition {
	return &apiextv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: strings.ToLower(kind) + "s." + group, Labels: map[string]string{inventory.LabelProvider: provider}},
		Spec: apiextv1.CustomResourceDefinitionSpec{
			Group: group, Names: apiextv1.CustomResourceDefinitionNames{Kind: kind, ListKind: kind + "List"},
			Versions: []apiextv1.CustomResourceDefinitionVersion{{Name: "v1alpha1", Storage: true}},
		},
	}
}

// managed returns an object of a kbridge group with the given spec and status.
func managed(group, kind, namespace, name string, spec, status map[string]any) *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: map[string]any{"spec": spec, "status": status}}
	u.SetGroupVersionKind(schema.GroupVersionKind{Group: group, Version: "v1alpha1", Kind: kind})
	u.SetNamespace(namespace)
	u.SetName(name)
	return u
}

// conditions returns a status with a Synced and a Ready condition.
func conditions(synced, reason, message, ready string) map[string]any {
	return map[string]any{"conditions": []any{
		map[string]any{"type": "Synced", "status": synced, "reason": reason, "message": message},
		map[string]any{"type": "Ready", "status": ready, "reason": "Available"},
	}}
}

// sample returns the objects of a small cluster: two ProviderConfigs, a drifted record and a bucket in sync.
func sample() []client.Object {
	status := conditions("False", "Drifted", "changed outside kbridge: ttl; drift policy Alert", "True")
	status["atProvider"] = map[string]any{"name": "nas.example.com", "ttl": int64(60), "id": "42"}
	status["lastSyncTime"] = "2026-01-02T03:04:05Z"
	record := managed(recordGroup, "Record", "web", "nas", map[string]any{
		"providerConfigRef": "unifi-home", "driftPolicy": "Alert", "deletionPolicy": "Orphan",
		"forProvider": map[string]any{"name": "nas.example.com", "ttl": int64(300), "comment": "<b>nas</b>"},
	}, status)
	record.SetAnnotations(map[string]string{"kbridge.io/external-name": "42"})
	record.SetLabels(map[string]string{"kbridge.io/discovered-by": "unifi-home"})
	return []client.Object{
		crd("unifi", recordGroup, "Record"), crd("aws", bucketGroup, "Bucket"), record,
		managed(bucketGroup, "Bucket", "web", "assets", map[string]any{"providerConfigRef": "aws-prod"}, conditions("True", "Synced", "", "True")),
		managed("kbridge.io", "ProviderConfig", "", "unifi-home", map[string]any{
			"provider": "unifi", "endpoint": "https://192.0.2.1/api", "allowedNamespaces": []any{"web"},
			"credentials": map[string]any{"source": "Secret", "secretRef": map[string]any{"name": "unifi-credentials"}},
			"discovery":   map[string]any{"mode": "Continuous", "namespace": "web"},
		}, map[string]any{"conditions": []any{map[string]any{"type": "Discovered", "status": "True", "reason": "Complete"}}}),
		managed("kbridge.io", "ProviderConfig", "", "aws-prod", map[string]any{"provider": "aws", "allowedNamespaces": []any{"*"}}, nil),
	}
}

// cluster returns a fake cluster; a nil list function reads it normally.
func cluster(t *testing.T, list func(client.WithWatch, client.ObjectList, ...client.ListOption) error, objs ...client.Object) client.Reader {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := apiextv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	b := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...)
	if list != nil {
		b = b.WithInterceptorFuncs(interceptor.Funcs{List: func(_ context.Context, c client.WithWatch, l client.ObjectList, opts ...client.ListOption) error {
			return list(c, l, opts...)
		}})
	}
	return b.Build()
}

// get sends a request to the handler and returns the answer.
func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), method, target, nil))
	return rec
}

// decode reads a JSON answer.
func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("answer %q: %v", rec.Body, err)
	}
	return v
}

func TestOverview(t *testing.T) {
	rec := get(t, Handler(cluster(t, nil, sample()...), Options{LocalOnly: true}), http.MethodGet, "http://localhost:8090/api/overview")
	if rec.Code != http.StatusOK {
		t.Fatalf("overview = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "unifi-credentials") {
		t.Error("the overview names a Secret")
	}
	view := decode[overview](t, rec)
	if len(view.Errors) != 0 || len(view.ProviderConfigs) != 2 || len(view.Resources) != 2 {
		t.Fatalf("overview = %+v", view)
	}
	if pc := view.ProviderConfigs[1]; pc.Name != "unifi-home" || pc.DiscoveryMode != "Continuous" || pc.Discovered.Reason != "Complete" {
		t.Errorf("ProviderConfig = %+v", pc)
	}
	if r := view.Resources[1]; r.Provider != "unifi" || r.Name != "nas" || r.State != stateDrifted || r.Reason != "Drifted" || r.ExternalName != "42" || r.LastSync == "" ||
		r.DriftPolicy != "Alert" || r.DeletionPolicy != "Orphan" {
		t.Errorf("drifted resource = %+v", r)
	}
	if r := view.Resources[0]; r.Kind != "Bucket" || r.State != stateSynced {
		t.Errorf("synced resource = %+v", r)
	}
}

func TestOverviewReportsTheKindsItCannotRead(t *testing.T) {
	c := cluster(t, func(c client.WithWatch, l client.ObjectList, opts ...client.ListOption) error {
		if kind := l.GetObjectKind().GroupVersionKind().Kind; kind == "RecordList" || kind == "ProviderConfigList" {
			return errors.New("forbidden")
		}
		return c.List(context.Background(), l, opts...)
	}, sample()...)
	rec := get(t, Handler(c, Options{LocalOnly: true}), http.MethodGet, "http://localhost/api/overview")
	view := decode[overview](t, rec)
	if rec.Code != http.StatusOK || len(view.Resources) != 1 || len(view.Errors) != 2 || !strings.Contains(view.Errors[1], "RecordList") {
		t.Errorf("overview = %d %+v, want the bucket and two errors", rec.Code, view)
	}
}

func TestReadingIsShared(t *testing.T) {
	var lists atomic.Int32
	c := cluster(t, func(c client.WithWatch, l client.ObjectList, opts ...client.ListOption) error {
		lists.Add(1)
		return c.List(context.Background(), l, opts...)
	}, sample()...)
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	h := newHandler(&server{cluster: c, now: func() time.Time { return now }, opts: Options{LocalOnly: true}})
	get(t, h, http.MethodGet, "http://localhost/api/overview")
	first := lists.Load()
	get(t, h, http.MethodGet, "http://localhost/api/overview")
	if lists.Load() != first {
		t.Error("a second request within the cache time read the cluster again")
	}
	now = now.Add(cacheTTL)
	get(t, h, http.MethodGet, "http://localhost/api/overview")
	if lists.Load() != 2*first {
		t.Errorf("%d lists after the cache time, want %d", lists.Load(), 2*first)
	}
}

func TestResource(t *testing.T) {
	h := Handler(cluster(t, nil, sample()...), Options{LocalOnly: true})
	rec := get(t, h, http.MethodGet, "http://localhost/api/resource?group="+recordGroup+"&kind=Record&namespace=web&name=nas")
	if rec.Code != http.StatusOK {
		t.Fatalf("resource = %d %s", rec.Code, rec.Body)
	}
	view := decode[detailView](t, rec)
	if view.Name != "nas" || view.DriftPolicy != "Alert" || view.DeletionPolicy != "Orphan" || view.DiscoveredBy != "unifi-home" || len(view.Conditions) != 2 {
		t.Errorf("resource = %+v", view)
	}
	states := map[string]string{}
	for _, f := range view.Fields {
		states[f.Name] = f.State
	}
	want := map[string]string{"comment": fieldUnobserved, "id": fieldUnmanaged, "name": fieldSame, "ttl": fieldDifferent}
	for name, state := range want {
		if states[name] != state || len(states) != len(want) {
			t.Errorf("fields = %v, want %v", states, want)
			break
		}
	}
}

func TestResourceErrors(t *testing.T) {
	h := Handler(cluster(t, nil, sample()...), Options{LocalOnly: true})
	for name, query := range map[string]string{
		"a kind that is not of kbridge": "group=&kind=Secret&namespace=web&name=unifi-credentials",
		"a ProviderConfig":              "group=kbridge.io&kind=ProviderConfig&namespace=web&name=aws-prod",
		"an absent resource":            "group=" + recordGroup + "&kind=Record&namespace=web&name=gone",
		"no namespace":                  "group=" + recordGroup + "&kind=Record&name=nas",
	} {
		if rec := get(t, h, http.MethodGet, "http://localhost/api/resource?"+query); rec.Code != http.StatusNotFound || decode[map[string]string](t, rec)["error"] == "" {
			t.Errorf("%s: %d %s, want 404 with an error", name, rec.Code, rec.Body)
		}
	}
	empty := Handler(cluster(t, nil), Options{LocalOnly: true})
	for _, path := range []string{"overview", "resource"} {
		if rec := get(t, empty, http.MethodGet, "http://localhost/api/"+path); rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "no kbridge CRD") {
			t.Errorf("%s without kbridge = %d %s", path, rec.Code, rec.Body)
		}
	}
}

func TestStateOf(t *testing.T) {
	deleting := managed(recordGroup, "Record", "web", "nas", nil, conditions("True", "Synced", "", "True"))
	deleting.SetDeletionTimestamp(&metav1.Time{Time: time.Now()})
	outdated := managed(recordGroup, "Record", "web", "nas", nil, conditions("True", "Synced", "", "True"))
	outdated.SetGeneration(2)
	of := func(synced, reason, ready string) *unstructured.Unstructured {
		return managed(recordGroup, "Record", "web", "nas", nil, conditions(synced, reason, "", ready))
	}
	for _, tc := range []struct {
		name string
		obj  *unstructured.Unstructured
		want string
	}{
		{"in sync", of("True", "Synced", "True"), stateSynced},
		{"ignored drift", of("True", "DriftIgnored", "True"), stateSynced},
		{"drift", of("False", "Drifted", "True"), stateDrifted},
		{"immutable drift", of("False", "ImmutableDrift", "True"), stateDrifted},
		{"deleted outside", of("False", "ExternallyDeleted", "False"), stateDrifted},
		{"API error", of("False", "APIError", "True"), stateFailing},
		{"not ready", of("True", "Synced", "False"), stateFailing},
		{"no status", managed(recordGroup, "Record", "web", "nas", nil, nil), statePending},
		{"spec not handled yet", outdated, statePending},
		{"deletion", deleting, stateDeleting},
	} {
		if got, _ := stateOf(*tc.obj); got != tc.want {
			t.Errorf("%s: state %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestProtection(t *testing.T) {
	c := cluster(t, nil, sample()...)
	for host, local := range map[string]bool{
		"localhost:8090": true, "LOCALHOST": true, "127.0.0.1:8090": true, "127.0.0.1": true, "[::1]:8090": true, "[::1]": true,
		"evil.example": false, "localhost.evil.example:8090": false, "192.0.2.1:8090": false, "": false,
	} {
		if got := loopbackHost(host); got != local {
			t.Errorf("loopbackHost(%q) = %v", host, got)
		}
	}
	if rec := get(t, Handler(c, Options{LocalOnly: true}), http.MethodGet, "http://evil.example/api/overview"); rec.Code != http.StatusForbidden {
		t.Errorf("foreign name on a loopback address = %d, want 403", rec.Code)
	}
	if rec := get(t, Handler(c, Options{}), http.MethodGet, "http://kbridge.example/healthz"); rec.Code != http.StatusOK {
		t.Errorf("any name on a public address = %d, want 200", rec.Code)
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		if rec := get(t, Handler(c, Options{LocalOnly: true}), method, "http://localhost/api/resource"); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s = %d, want 405", method, rec.Code)
		}
	}
}

// The content security policy only lets the page load its own files, so an inline script, style or foreign URL would silently fail.
func TestPage(t *testing.T) {
	h := Handler(cluster(t, nil), Options{LocalOnly: true})
	page := get(t, h, http.MethodGet, "http://localhost/")
	if page.Code != http.StatusOK || !strings.Contains(page.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("page = %d, headers %v", page.Code, page.Header())
	}
	if policy := page.Header().Get("Content-Security-Policy"); strings.Contains(policy, "https:") {
		t.Errorf("the policy without logos allows another site: %s", policy)
	}
	for _, m := range regexp.MustCompile(`(?:src|href)="([^"]*)"`).FindAllStringSubmatch(page.Body.String(), -1) {
		if strings.HasPrefix(m[1], "#") {
			continue // A tab of the page itself.
		}
		if rec := get(t, h, http.MethodGet, "http://localhost/"+m[1]); rec.Code != http.StatusOK {
			t.Errorf("the page loads %q, which answers %d", m[1], rec.Code)
		}
	}
	if m := regexp.MustCompile(` style="|<style|<script>| on[a-z]+="`).FindString(page.Body.String()); m != "" {
		t.Errorf("the page holds inline code %q, which its own policy blocks", m)
	}
	for _, name := range []string{"app.js", "map.js"} {
		script := get(t, h, http.MethodGet, "http://localhost/"+name).Body.String()
		if m := regexp.MustCompile(`innerHTML|insertAdjacentHTML|document\.write|eval\(`).FindString(script); m != "" {
			t.Errorf("%s uses %s: text from the cluster must never become HTML", name, m)
		}
	}
}

// Logos come from one directory of one other site, which both the policy and the page name.
func TestLogos(t *testing.T) {
	for _, logos := range []bool{true, false} {
		rec := get(t, Handler(cluster(t, nil, sample()...), Options{Logos: logos}), http.MethodGet, "http://localhost/api/overview")
		inPolicy := strings.Contains(rec.Header().Get("Content-Security-Policy"), "img-src 'self' "+logoSource+";")
		if inPage := strings.Contains(rec.Body.String(), `"logoSource":"`+logoSource+`"`); inPolicy != logos || inPage != logos {
			t.Errorf("logos %v: in the policy %v, in the page %v", logos, inPolicy, inPage)
		}
	}
}
