package loadtest

import (
	"maps"
	"net/http"
	"strings"
	"sync"
)

// Snapshot is a copy of the Kubernetes request counters: the total, and the count of each "verb resource" key.
type Snapshot struct {
	Total int64
	ByKey map[string]int64
}

// Since returns the requests that were made after before.
func (s Snapshot) Since(before Snapshot) Snapshot {
	out := Snapshot{Total: s.Total - before.Total, ByKey: map[string]int64{}}
	for k, n := range s.ByKey {
		if d := n - before.ByKey[k]; d != 0 {
			out.ByKey[k] = d
		}
	}
	return out
}

// KubeCounter counts the Kubernetes API requests of the clients that it wraps, by verb and resource.
type KubeCounter struct {
	mu   sync.Mutex
	snap Snapshot
}

// NewKubeCounter returns a counter with no requests.
func NewKubeCounter() *KubeCounter {
	return &KubeCounter{snap: Snapshot{ByKey: map[string]int64{}}}
}

// Wrap returns a transport that counts the requests and sends them through next. It has the signature that
// rest.Config.Wrap takes.
func (c *KubeCounter) Wrap(next http.RoundTripper) http.RoundTripper {
	return countingTransport{counter: c, next: next}
}

// Snapshot returns a copy of the counters.
func (c *KubeCounter) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Snapshot{Total: c.snap.Total, ByKey: maps.Clone(c.snap.ByKey)}
}

// add counts one request.
func (c *KubeCounter) add(req *http.Request) {
	key := K8sKey(req.Method, req.URL.Path, req.URL.Query().Get("watch"))
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.Total++
	c.snap.ByKey[key]++
}

// countingTransport counts each request before it sends it through the next transport.
type countingTransport struct {
	counter *KubeCounter
	next    http.RoundTripper
}

// RoundTrip counts the request, then sends it.
func (t countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.counter.add(req)
	return t.next.RoundTrip(req)
}

// K8sKey names the verb and the resource of an API request, such as "list items" or "patch items/status".
func K8sKey(method, path, watch string) string {
	parts := apiParts(path)
	if len(parts) == 0 {
		return strings.ToLower(method) + " unknown"
	}
	resource := parts[0]
	if len(parts) > 2 {
		resource += "/" + parts[2]
	}
	return verbOf(method, len(parts) > 1, watch) + " " + resource
}

// apiParts returns the path below the API group and version and below the namespace, as the resource, name and
// subresource segments.
func apiParts(path string) []string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case parts[0] == "api" && len(parts) >= 2:
		parts = parts[2:]
	case parts[0] == "apis" && len(parts) >= 3:
		parts = parts[3:]
	}
	if len(parts) >= 3 && parts[0] == "namespaces" {
		parts = parts[2:]
	}
	if len(parts) == 1 && parts[0] == "" {
		return nil
	}
	return parts
}

// verbOf maps an HTTP method to the Kubernetes verb, where a GET without a name is a list or a watch.
func verbOf(method string, named bool, watch string) string {
	switch method {
	case http.MethodGet:
		switch {
		case named:
			return "get"
		case watch == "true":
			return "watch"
		}
		return "list"
	case http.MethodPost:
		return "create"
	case http.MethodPut:
		return "update"
	case http.MethodPatch:
		return "patch"
	case http.MethodDelete:
		return "delete"
	}
	return strings.ToLower(method)
}
