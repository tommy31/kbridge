package engine

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// discoveryBlock lists the widgets and takes over those with a size, under a name built from their identifier.
const discoveryBlock = `  discovery:
    steps:
      - name: list
        method: GET
        path: /widgets
    items: 'steps.list.body.items.map(w, {"ref": w.id})'
    id: 'string(spec.ref)'
    forProvider: 'observed.size == 0 ? dyn(null) : dyn({"size": observed.size})'
    name: '"widget-" + id'
`

// listing adds a GET /widgets that lists every widget to the widget API.
type listing struct{ *widgetAPI }

// ServeHTTP answers the listing call and passes the others on.
func (l listing) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/widgets" && r.Header.Get("Authorization") == "Bearer tok" {
		l.mu.Lock()
		items := []map[string]any{}
		for id := range l.items {
			n, _ := strconv.Atoi(id)
			items = append(items, map[string]any{"id": n})
		}
		l.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return
	}
	l.widgetAPI.ServeHTTP(w, r)
}

// startDiscovery serves widgets that the listing shows, and returns the engine and a resource whose discovery is block.
func startDiscovery(t *testing.T, block string) (*widgetAPI, *Engine, *Call) {
	t.Helper()
	api, e, _ := startWidgets(t)
	r := loadResource(t, strings.Replace(testProvider, "ENDPOINT", serverURL(t, listing{api}), 1), testResource+block)
	c := newCall(r, map[string]any{"ignored": true}, "ignored")
	return api, e, &c
}

func TestDiscover(t *testing.T) {
	api, e, c := startDiscovery(t, discoveryBlock)
	api.items["1"] = map[string]any{"size": 3}
	// A size of 0 makes forProvider skip it, gone makes the read find it absent.
	api.items["2"] = map[string]any{"size": 0}
	api.items["3"] = map[string]any{"gone": true}
	found, err := e.Discover(context.Background(), *c)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 {
		t.Fatalf("Discover() = %+v, want widget 1 only", found)
	}
	f := found[0]
	if f.Err != nil || f.ID != "1" || f.Name != "widget-1" || !Equal(f.ForProvider, map[string]any{"size": int64(3)}) {
		t.Fatalf("Discover() = %+v", f)
	}
}

func TestDiscoverItemErrors(t *testing.T) {
	tests := []struct{ name, old, replacement, want string }{
		{"item not a map", `items: 'steps.list.body.items.map(w, {"ref": w.id})'`, `items: 'steps.list.body.items.map(w, w.id)'`, "want a map"},
		{"empty id", `id: 'string(spec.ref)'`, `id: '""'`, "empty external name"},
		{"id error", `id: 'string(spec.ref)'`, `id: 'string(spec.nope)'`, "discovery id"},
		{"create id without steps", "    id: 'string(spec.ref)'\n", "", "discovery item: create id"},
		{"forProvider not a map", `forProvider: 'observed.size == 0 ? dyn(null) : dyn({"size": observed.size})'`, `forProvider: '[1]'`, "want a map or null"},
		{"forProvider error", `forProvider: 'observed.size == 0 ? dyn(null) : dyn({"size": observed.size})'`, `forProvider: 'observed.nope'`, "discovery forProvider"},
		{"name error", `name: '"widget-" + id'`, `name: 'string(observed.nope)'`, "discovery name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api, e, c := startDiscovery(t, replaceOnce(t, discoveryBlock, tt.old, tt.replacement))
			api.items["1"] = map[string]any{"size": 3}
			found, err := e.Discover(context.Background(), *c)
			if err != nil || len(found) != 1 || found[0].Err == nil || !strings.Contains(found[0].Err.Error(), tt.want) {
				t.Fatalf("Discover() = %+v, %v, want an item error containing %q", found, err, tt.want)
			}
		})
	}
}

func TestDiscoverReadError(t *testing.T) {
	api, e, c := startDiscovery(t, discoveryBlock)
	api.items["1"] = map[string]any{"size": 3}
	c.Credentials.Values["token"] = "nope"
	// The listing succeeds only with the right token, so a bad one fails the whole pass.
	if _, err := e.Discover(context.Background(), *c); err == nil || !strings.Contains(err.Error(), "discovery step list") {
		t.Fatalf("Discover() error = %v, want the listing to fail", err)
	}
}

func TestDiscoverErrors(t *testing.T) {
	_, e, r := startWidgets(t)
	if _, err := e.Discover(context.Background(), newCall(r, nil, "")); err == nil || !strings.Contains(err.Error(), "no discovery") {
		t.Fatalf("Discover() without discovery error = %v", err)
	}
	_, e, c := startDiscovery(t, replaceOnce(t, discoveryBlock, `items: 'steps.list.body.items.map(w, {"ref": w.id})'`, `items: '{"a": 1}'`))
	if _, err := e.Discover(context.Background(), *c); err == nil || !strings.Contains(err.Error(), "want a list") {
		t.Fatalf("Discover() with a map of items error = %v", err)
	}
	_, e, c = startDiscovery(t, replaceOnce(t, discoveryBlock, `items: 'steps.list.body.items.map(w, {"ref": w.id})'`, `items: 'steps.list.body.nope'`))
	if _, err := e.Discover(context.Background(), *c); err == nil || !strings.Contains(err.Error(), "discovery items") {
		t.Fatalf("Discover() with failing items error = %v", err)
	}
}

func TestDiscoverScopes(t *testing.T) {
	scoped := replaceOnce(t, discoveryBlock, "  discovery:\n", "  discovery:\n    scope:\n      items: '[{\"zone\": \"a\"}, 5, {\"zone\": \"b\"}]'\n")
	scoped = replaceOnce(t, scoped, `items: 'steps.list.body.items.map(w, {"ref": w.id})'`,
		`items: 'spec.zone == "b" ? [] : steps.list.body.items.map(w, {"ref": w.id})'`)
	api, e, c := startDiscovery(t, scoped)
	api.items["1"] = map[string]any{"size": 3}
	found, err := e.Discover(context.Background(), *c)
	// Scope a finds the widget, the scope that is not a map fails alone, and scope b finds nothing.
	if err != nil || len(found) != 2 || found[0].ID != "1" || found[1].Err == nil || !strings.Contains(found[1].Err.Error(), "discovery scope 1") {
		t.Fatalf("Discover() = %+v, %v", found, err)
	}
	failing := replaceOnce(t, scoped, "      items: '[{\"zone\": \"a\"}, 5, {\"zone\": \"b\"}]'\n", "      items: '[{\"zone\": \"a\"}]'\n")
	_, e, c = startDiscovery(t, failing)
	c.Credentials.Values["token"] = "nope"
	if found, err := e.Discover(context.Background(), *c); err != nil || len(found) != 1 || found[0].Err == nil {
		t.Fatalf("Discover() with a failing listing in a scope = %+v, %v", found, err)
	}
	broken := replaceOnce(t, scoped, "      items: '[{\"zone\": \"a\"}, 5, {\"zone\": \"b\"}]'\n", "      items: '{}'\n")
	_, e, c = startDiscovery(t, broken)
	if _, err := e.Discover(context.Background(), *c); err == nil || !strings.Contains(err.Error(), "discovery scope items") {
		t.Fatalf("Discover() with scope items that are not a list error = %v", err)
	}
}

func TestDiscoverEndpoint(t *testing.T) {
	api, e, _ := startWidgets(t)
	api.items["1"] = map[string]any{"size": 3}
	url := serverURL(t, listing{api})
	// The resource endpoint points nowhere, so only the discovery endpoint can serve the listing.
	block := replaceOnce(t, discoveryBlock, "  discovery:\n", "  discovery:\n    endpoint: "+url+"\n")
	r := loadResource(t, strings.Replace(testProvider, "ENDPOINT", url, 1), testResource+block)
	found, err := e.Discover(context.Background(), newCall(r, nil, ""))
	if err != nil || len(found) != 1 || found[0].Err != nil {
		t.Fatalf("Discover() = %+v, %v", found, err)
	}
}
