package engine

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"kbridge/internal/descriptor"
	"kbridge/internal/outbound"
)

const testProvider = `apiVersion: kbridge.io/v1alpha1
kind: Provider
metadata:
  name: acme
spec:
  endpoint: ENDPOINT
  allowedHosts: ['^127\.0\.0\.1:[0-9]+$', '^api\.acme\.test$']
  encoding: json
  auth:
    type: bearer
  rateLimit:
    rps: 1000
    burst: 1000
  timeout: 5s
  retryable: [429, 503]
  errorMessage: 'type(response.body) == map && has(response.body.message) ? string(response.body.message) : ""'
`

const testResource = `apiVersion: kbridge.io/v1alpha1
kind: Resource
metadata:
  name: widget
spec:
  provider: acme
  crd:
    group: acme.kbridge.io
    version: v1alpha1
    kind: Widget
    immutable: [name]
    schema:
      type: object
      properties:
        name: {type: string}
        size: {type: integer}
  params:
    name: spec.name
  headers:
    X-Trace: meta.uid
    X-Optional: spec.?optional.orValue("")
  operations:
    read:
      steps:
        - name: get
          method: GET
          path: /widgets/{id}
          absentOn: [404]
      observe: 'has(steps.get.body.gone) ? null : dyn({"size": steps.get.body.size})'
    create:
      steps:
        - name: post
          method: POST
          path: /widgets
          body: '{"name": spec.name, "size": spec.size}'
      id: string(steps.post.body.id)
    update:
      steps:
        - method: PATCH
          path: /widgets/{id}
          when: '"size" in changed'
          body: '{"size": spec.size}'
    delete:
      steps:
        - method: DELETE
          path: /widgets/{id}
          accept: [404]
`

// replaceOnce swaps old for replacement and fails when old is not found exactly once.
func replaceOnce(t *testing.T, s, old, replacement string) string {
	t.Helper()
	if strings.Count(s, old) != 1 {
		t.Fatalf("fixture must contain %q exactly once", old)
	}
	return strings.Replace(s, old, replacement, 1)
}

// loadResource validates a provider and a resource document and returns the resource.
func loadResource(t *testing.T, provider, resource string) *descriptor.Resource {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{"p.yaml": provider, "r.yaml": resource} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	set, err := descriptor.Load(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	return set.Resources[0]
}

// newCall builds a call with bearer credentials.
func newCall(r *descriptor.Resource, spec map[string]any, id string) Call {
	return Call{
		Resource:    r,
		Credentials: Credentials{Values: map[string]string{"token": "tok"}},
		LimiterKey:  "pc",
		Vars:        descriptor.Vars{Spec: spec, Meta: map[string]any{"uid": "u-1"}, ID: id},
	}
}

// widgetAPI is an in-memory widget service.
type widgetAPI struct {
	mu       sync.Mutex
	items    map[string]map[string]any
	next     int
	requests int
	header   http.Header
}

// ServeHTTP implements create, read, patch and delete on /widgets.
func (a *widgetAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests++
	a.header = r.Header.Clone()
	if r.Header.Get("Authorization") != "Bearer tok" {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"message": "bad token"})
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/widgets/")
	var in map[string]any
	_ = json.NewDecoder(r.Body).Decode(&in)
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/widgets":
		a.next++
		in["id"] = a.next
		a.items[strconv.Itoa(a.next)] = in
		writeJSON(w, http.StatusCreated, in)
	case a.items[id] == nil:
		writeJSON(w, http.StatusNotFound, map[string]any{"message": "no widget"})
	case r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, a.items[id])
	case r.Method == http.MethodPatch:
		a.items[id]["size"] = in["size"]
		writeJSON(w, http.StatusOK, a.items[id])
	case r.Method == http.MethodDelete:
		delete(a.items, id)
		w.WriteHeader(http.StatusNoContent)
	}
}

// writeJSON writes a JSON response.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// startWidgets serves a fresh widget API and returns it with an engine and the resource.
func startWidgets(t *testing.T) (*widgetAPI, *Engine, *descriptor.Resource) {
	t.Helper()
	api := &widgetAPI{items: map[string]map[string]any{}}
	srv := httptest.NewTLSServer(api)
	t.Cleanup(srv.Close)
	r := loadResource(t, strings.Replace(testProvider, "ENDPOINT", srv.URL, 1), testResource)
	return api, New(outbound.New(srv.Client().Transport, srv.Client().Transport)), r
}

func TestLifecycle(t *testing.T) {
	api, e, r := startWidgets(t)
	ctx := context.Background()
	spec := map[string]any{"name": "w", "size": int64(3)}

	id, err := e.Create(ctx, newCall(r, spec, ""))
	if err != nil || id != "1" {
		t.Fatalf("Create() = %q, %v", id, err)
	}
	if api.header.Get("X-Trace") != "u-1" || api.header.Get("X-Optional") != "" || api.header.Get("Content-Type") != "application/json" {
		t.Fatalf("unexpected request headers %v", api.header)
	}
	obs, err := e.Read(ctx, newCall(r, spec, id))
	if err != nil || !obs.Exists || obs.State["size"] != int64(3) {
		t.Fatalf("Read() = %+v, %v", obs, err)
	}

	update := newCall(r, map[string]any{"name": "w", "size": int64(5)}, id)
	before := api.requests
	if err := e.Update(ctx, update); err != nil || api.requests != before {
		t.Fatalf("Update() without changed fields = %v, sent %d requests", err, api.requests-before)
	}
	update.Vars.Changed = []string{"size"}
	if err := e.Update(ctx, update); err != nil || api.items[id]["size"] != float64(5) {
		t.Fatalf("Update() = %v, stored %v", err, api.items[id])
	}

	if err := e.Delete(ctx, newCall(r, spec, id)); err != nil || len(api.items) != 0 {
		t.Fatalf("Delete() = %v, left %v", err, api.items)
	}
	if err := e.Delete(ctx, newCall(r, spec, id)); err != nil {
		t.Fatalf("Delete() of a missing widget = %v, want the accepted 404", err)
	}
	if obs, err := e.Read(ctx, newCall(r, spec, id)); err != nil || obs.Exists {
		t.Fatalf("Read() after delete = %+v, %v", obs, err)
	}
}

func TestReadProjection(t *testing.T) {
	api, e, r := startWidgets(t)
	api.items["7"] = map[string]any{"gone": true}
	if obs, err := e.Read(context.Background(), newCall(r, nil, "7")); err != nil || obs.Exists {
		t.Fatalf("null projection: Read() = %+v, %v", obs, err)
	}
	api.items["8"] = map[string]any{"size": 1}
	observe := `observe: 'has(steps.get.body.gone) ? null : dyn({"size": steps.get.body.size})'`
	for projection, want := range map[string]string{`observe: '[1]'`: "want a map or null", `observe: 'steps.get.body.nope'`: "read observe"} {
		listing := loadResource(t, strings.Replace(testProvider, "ENDPOINT", serverURL(t, api), 1), replaceOnce(t, testResource, observe, projection))
		if _, err := e.Read(context.Background(), newCall(listing, nil, "8")); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: error = %v, want %q", projection, err, want)
		}
	}
}

// serverURL serves api on a new TLS server and returns its URL; the engine under test trusts every test certificate.
func serverURL(t *testing.T, api http.Handler) string {
	t.Helper()
	srv := httptest.NewTLSServer(api)
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestCreateErrors(t *testing.T) {
	api, e, _ := startWidgets(t)
	url := serverURL(t, api)
	tests := map[string]string{
		`'""'`:                             "empty external name",
		`string(steps.post.body.missing)`:  "create id",
		`string(steps.post.body.id) + "x"`: "",
	}
	for id, want := range tests {
		t.Run(id, func(t *testing.T) {
			r := loadResource(t, strings.Replace(testProvider, "ENDPOINT", url, 1),
				replaceOnce(t, testResource, "id: string(steps.post.body.id)", "id: "+id))
			_, err := e.Create(context.Background(), newCall(r, map[string]any{"name": "w", "size": int64(1)}, ""))
			if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
				t.Fatalf("Create() error = %v, want %q", err, want)
			}
		})
	}
}

func TestUpdateWithoutOperation(t *testing.T) {
	update := "    update:\n      steps:\n        - method: PATCH\n          path: /widgets/{id}\n          when: '\"size\" in changed'\n          body: '{\"size\": spec.size}'\n"
	resource := replaceOnce(t, replaceOnce(t, testResource, update, ""), "immutable: [name]", "immutable: [name, size]")
	r := loadResource(t, strings.Replace(testProvider, "ENDPOINT", "https://api.acme.test", 1), resource)
	if err := New(outbound.New(http.DefaultTransport, http.DefaultTransport)).Update(context.Background(), newCall(r, nil, "1")); err == nil {
		t.Fatal("Update() without an update operation succeeded")
	}
}

func TestAPIErrors(t *testing.T) {
	tests := []struct {
		name      string
		handler   http.HandlerFunc
		status    int
		message   string
		retryable bool
		after     time.Duration
	}{
		{"retryable", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "7")
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"message": "busy"})
		}, 503, "busy", true, 7 * time.Second},
		{"terminal", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusConflict, map[string]any{"message": "exists"})
		}, 409, "exists", false, 0},
		{"html body", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, "<html>proxy</html>")
		}, 502, "", false, 0},
		{"redirect", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://elsewhere.test/", http.StatusFound)
		}, 302, "", false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := loadResource(t, strings.Replace(testProvider, "ENDPOINT", serverURL(t, tt.handler), 1), testResource)
			_, err := New(outbound.New(insecureTransport(), insecureTransport())).Read(context.Background(), newCall(r, nil, "1"))
			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("error = %v, want *APIError", err)
			}
			if apiErr.Status != tt.status || apiErr.Message != tt.message || apiErr.Retryable != tt.retryable || apiErr.RetryAfter != tt.after {
				t.Fatalf("APIError = %+v", apiErr)
			}
		})
	}
}

// insecureTransport trusts the self-signed certificates of test servers.
func insecureTransport() http.RoundTripper {
	return &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} // #nosec G402 -- test servers only.
}

func TestAPIErrorFormatting(t *testing.T) {
	if got := (&APIError{Status: 409}).Error(); got != "HTTP 409" {
		t.Fatalf("Error() = %q", got)
	}
	if got := (&APIError{Status: 409, Message: "exists"}).Error(); got != "HTTP 409: exists" {
		t.Fatalf("Error() = %q", got)
	}
}

func TestErrorMessageExpressionFailure(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusConflict, map[string]any{"other": 1})
	})
	provider := replaceOnce(t, strings.Replace(testProvider, "ENDPOINT", serverURL(t, handler), 1),
		`errorMessage: 'type(response.body) == map && has(response.body.message) ? string(response.body.message) : ""'`,
		`errorMessage: 'string(response.body.message)'`)
	r := loadResource(t, provider, testResource)
	_, err := New(outbound.New(insecureTransport(), insecureTransport())).Read(context.Background(), newCall(r, nil, "1"))
	if err == nil || !strings.Contains(err.Error(), "errorMessage expression failed") {
		t.Fatalf("error = %v", err)
	}
}

func TestDecodeFailures(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{"invalid json", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "{") }, "decode json response"},
		{"trailing json", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "{} {}") }, "unexpected data"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := loadResource(t, strings.Replace(testProvider, "ENDPOINT", serverURL(t, tt.handler), 1), testResource)
			_, err := New(outbound.New(insecureTransport(), insecureTransport())).Read(context.Background(), newCall(r, nil, "1"))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestRequestBuildErrors(t *testing.T) {
	r := loadResource(t, strings.Replace(testProvider, "ENDPOINT", "https://api.acme.test", 1), testResource)
	e := New(outbound.New(insecureTransport(), insecureTransport()))
	ctx := context.Background()
	noMeta := newCall(r, map[string]any{"name": "w", "size": int64(1)}, "1")
	noMeta.Vars.Meta = nil
	if _, err := e.Read(ctx, noMeta); err == nil || !strings.Contains(err.Error(), "header X-Trace") {
		t.Fatalf("header error = %v", err)
	}
	if _, err := e.Create(ctx, newCall(r, map[string]any{}, "")); err == nil || !strings.Contains(err.Error(), "body:") {
		t.Fatalf("body error = %v", err)
	}
	badWhen := newCall(r, map[string]any{"size": int64(1)}, "1")
	r.Spec.Operations.Update.Steps[0].When = r.Spec.Params["name"]
	if err := e.Update(ctx, badWhen); err == nil {
		t.Fatal("Update() with a when that is not a boolean succeeded")
	}
}

func TestRenderURL(t *testing.T) {
	resource := replaceOnce(t, testResource, "    name: spec.name\n", "    name: spec.name\n    sub: spec.sub\n")
	resource = replaceOnce(t, resource, "  provider: acme\n", "  provider: acme\n  endpoint: https://{sub}.acme.test\n")
	r := loadResource(t, strings.Replace(testProvider, "ENDPOINT", "https://api.acme.test", 1), resource)
	read := &r.Spec.Operations.Read.Steps[0]
	tests := []struct {
		sub, id, want, err string
	}{
		{"api", "a/b", "https://api.acme.test/widgets/a%2Fb", ""},
		{"evil", "1", "", "is not allowed"},
		{"A.b", "1", "", "not a lowercase DNS label"},
		{"api", "", "", "not a valid path segment"},
		{"api", "..", "", "not a valid path segment"},
	}
	for _, tt := range tests {
		t.Run(tt.sub+"/"+tt.id, func(t *testing.T) {
			got, err := renderURL(context.Background(), Call{Resource: r}, read, descriptor.Vars{Spec: map[string]any{"sub": tt.sub}, ID: tt.id})
			if got != tt.want || (tt.err == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.err)) {
				t.Fatalf("renderURL() = %q, %v; want %q, %q", got, err, tt.want, tt.err)
			}
		})
	}
	if _, err := renderURL(context.Background(), Call{Resource: r}, read, descriptor.Vars{ID: "1"}); err == nil || !strings.Contains(err.Error(), "param sub") {
		t.Fatalf("missing param error = %v", err)
	}
}

func TestXMLProvider(t *testing.T) {
	var gotMD5, gotType, gotBody string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		gotMD5, gotType, gotBody = r.Header.Get("Content-MD5"), r.Header.Get("Content-Type"), string(raw)
		_, _ = io.WriteString(w, `<Result xmlns="urn:x"><id>9</id></Result>`)
	})
	provider := replaceOnce(t, strings.Replace(testProvider, "ENDPOINT", serverURL(t, handler), 1), "encoding: json", "encoding: xml\n  contentMD5: true")
	provider = replaceOnce(t, provider, `errorMessage: 'type(response.body) == map && has(response.body.message) ? string(response.body.message) : ""'`+"\n", "")
	resource := replaceOnce(t, testResource, `body: '{"name": spec.name, "size": spec.size}'`, `body: '{"Widget": {"Name": spec.name}}'`)
	resource = replaceOnce(t, resource, "id: string(steps.post.body.id)", "id: steps.post.body.Result.id")
	r := loadResource(t, provider, resource)
	id, err := New(outbound.New(insecureTransport(), insecureTransport())).Create(context.Background(), newCall(r, map[string]any{"name": "w"}, ""))
	if err != nil || id != "9" {
		t.Fatalf("Create() = %q, %v", id, err)
	}
	if gotBody != "<Widget><Name>w</Name></Widget>" || gotType != "application/xml" || gotMD5 != "6Uo7RJQE6h39f/0C+5uUMQ==" {
		t.Fatalf("request body %q, type %q, md5 %q", gotBody, gotType, gotMD5)
	}
}

func TestRetryAfter(t *testing.T) {
	future := time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)
	past := time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat)
	for v, positive := range map[string]bool{"7": true, future: true, "0": false, "": false, past: false, "soon": false} {
		if got := retryAfter(v); (got > 0) != positive {
			t.Fatalf("retryAfter(%q) = %v", v, got)
		}
	}
}

func TestLabel(t *testing.T) {
	if got := label(3, &descriptor.Step{}); got != "3" {
		t.Fatalf("label() = %q", got)
	}
}

func TestSelfHostedEndpoint(t *testing.T) {
	provider := replaceOnce(t, testProvider, "  endpoint: ENDPOINT\n  allowedHosts: ['^127\\.0\\.0\\.1:[0-9]+$', '^api\\.acme\\.test$']\n", "  selfHosted: true\n")
	r := loadResource(t, provider, testResource)
	read := &r.Spec.Operations.Read.Steps[0]
	tests := []struct{ endpoint, want, err string }{
		{"https://192.168.1.1/api", "https://192.168.1.1/api/widgets/1", ""},
		{"https://gateway.test:8443", "https://gateway.test:8443/widgets/1", ""},
		{"http://192.168.1.1", "", "is not allowed"},
		{"", "", "is not allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.endpoint, func(t *testing.T) {
			got, err := renderURL(context.Background(), Call{Resource: r, Endpoint: tt.endpoint}, read, descriptor.Vars{ID: "1"})
			if got != tt.want || (tt.err == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.err)) {
				t.Fatalf("renderURL() = %q, %v; want %q, %q", got, err, tt.want, tt.err)
			}
		})
	}
}

// TestCreateSendsForm checks that a form step sends its fields urlencoded, with the values that are not texts as JSON.
func TestCreateSendsForm(t *testing.T) {
	var gotType, gotBody string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		gotType, gotBody = r.Header.Get("Content-Type"), string(raw)
		_, _ = io.WriteString(w, `{"id": 9}`)
	})
	provider := strings.Replace(testProvider, "ENDPOINT", serverURL(t, handler), 1)
	resource := replaceOnce(t, testResource, `body: '{"name": spec.name, "size": spec.size}'`,
		"form: true\n          body: '{\"name\": spec.name, \"json\": {\"size\": spec.size}}'")
	r := loadResource(t, provider, resource)
	id, err := New(outbound.New(insecureTransport(), insecureTransport())).Create(context.Background(), newCall(r, map[string]any{"name": "a b", "size": int64(3)}, ""))
	if err != nil || id != "9" {
		t.Fatalf("Create() = %q, %v", id, err)
	}
	if gotBody != "json=%7B%22size%22%3A3%7D&name=a+b" || gotType != FormMediaType {
		t.Fatalf("request body %q, type %q", gotBody, gotType)
	}
}

// TestFormBodyMustBeAMap checks that a form step refuses a body without fields.
func TestFormBodyMustBeAMap(t *testing.T) {
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the request must not be sent") })
	provider := strings.Replace(testProvider, "ENDPOINT", serverURL(t, handler), 1)
	resource := replaceOnce(t, testResource, `body: '{"name": spec.name, "size": spec.size}'`, "form: true\n          body: '[spec.name]'")
	r := loadResource(t, provider, resource)
	_, err := New(outbound.New(insecureTransport(), insecureTransport())).Create(context.Background(), newCall(r, map[string]any{"name": "w"}, ""))
	if err == nil || !strings.Contains(err.Error(), "a form body must be a map of fields") {
		t.Fatalf("Create() error = %v", err)
	}
}
