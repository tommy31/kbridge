package loadtest

import (
	"net/http"
	"net/url"
	"testing"
)

// roundTripFunc adapts a function to the RoundTripper interface.
type roundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip calls the function.
func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestK8sKey names the verb and the resource of each kind of API path.
func TestK8sKey(t *testing.T) {
	cases := []struct {
		method, path, watch, want string
	}{
		{http.MethodGet, "/api/v1/namespaces/web/secrets/s", "", "get secrets"},
		{http.MethodGet, "/api/v1/namespaces/web/secrets", "", "list secrets"},
		{http.MethodGet, "/api/v1/namespaces/web/secrets", "true", "watch secrets"},
		{http.MethodGet, "/apis/load.kbridge.io/v1alpha1/namespaces/web/items", "", "list items"},
		{http.MethodPatch, "/apis/load.kbridge.io/v1alpha1/namespaces/web/items/x/status", "", "patch items/status"},
		{http.MethodPost, "/api/v1/namespaces/kbridge/events", "", "create events"},
		{http.MethodPut, "/apis/kbridge.io/v1alpha1/providerconfigs/x", "", "update providerconfigs"},
		{http.MethodDelete, "/apis/load.kbridge.io/v1alpha1/namespaces/web/items/x", "", "delete items"},
		{http.MethodGet, "/api/v1/namespaces/web", "", "get namespaces"},
		{http.MethodGet, "/api/v1/namespaces", "", "list namespaces"},
		{http.MethodHead, "/api/v1/pods", "", "head pods"},
		{http.MethodGet, "/", "", "get unknown"},
		{http.MethodGet, "/api/v1", "", "get unknown"},
	}
	for _, tc := range cases {
		if got := K8sKey(tc.method, tc.path, tc.watch); got != tc.want {
			t.Errorf("K8sKey(%s %s watch=%q) = %q, want %q", tc.method, tc.path, tc.watch, got, tc.want)
		}
	}
}

// TestKubeCounterCountsEachRequest counts the requests that a wrapped transport sends, and the difference of two snapshots.
func TestKubeCounterCountsEachRequest(t *testing.T) {
	counter := NewKubeCounter()
	var sent int
	next := roundTripFunc(func(*http.Request) (*http.Response, error) {
		sent++
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
	rt := counter.Wrap(next)
	send := func(method, path string) {
		req := &http.Request{Method: method, URL: &url.URL{Path: path}}
		resp, err := rt.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
	send(http.MethodGet, "/api/v1/namespaces/web/secrets/s")
	before := counter.Snapshot()
	send(http.MethodPatch, "/apis/load.kbridge.io/v1alpha1/namespaces/web/items/x")
	send(http.MethodPatch, "/apis/load.kbridge.io/v1alpha1/namespaces/web/items/y")
	after := counter.Snapshot()

	if sent != 3 || after.Total != 3 || before.Total != 1 {
		t.Fatalf("sent %d, totals before %d after %d; want 3, 1 and 3", sent, before.Total, after.Total)
	}
	diff := after.Since(before)
	if diff.Total != 2 || diff.ByKey["patch items"] != 2 || len(diff.ByKey) != 1 {
		t.Fatalf("difference %+v, want two patch items", diff)
	}
	if after.ByKey["get secrets"] != 1 {
		t.Fatalf("snapshot by key %v", after.ByKey)
	}
}

// TestSnapshotSinceDropsUnchangedKeys keeps only the keys that changed in the window.
func TestSnapshotSinceDropsUnchangedKeys(t *testing.T) {
	before := Snapshot{Total: 5, ByKey: map[string]int64{"get pods": 5}}
	after := Snapshot{Total: 5, ByKey: map[string]int64{"get pods": 5}}
	if d := after.Since(before); d.Total != 0 || len(d.ByKey) != 0 {
		t.Fatalf("difference of equal snapshots is %+v", d)
	}
}
