package descriptor

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const baseProvider = `apiVersion: kbridge.io/v1alpha1
kind: Provider
metadata:
  name: acme
spec:
  endpoint: https://api.acme.test/v1
  allowedHosts: ['^api\.acme\.test$']
  encoding: json
  auth:
    type: bearer
  rateLimit:
    rps: 5
    burst: 10
  timeout: 10s
  retryable: [429, 503]
  errorMessage: 'has(response.body.message) ? string(response.body.message) : ""'
`

const baseResource = `apiVersion: kbridge.io/v1alpha1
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
        name:
          type: string
        size:
          type: integer
  params:
    widget: id
    label: spec.name
  headers:
    X-Trace: meta.uid
  operations:
    read:
      steps:
        - name: get
          method: GET
          path: /widgets/{widget}
          absentOn: [404]
      observe: '{"size": steps.get.body.size}'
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
          path: /widgets/{widget}/size
          when: '"size" in changed'
          body: '{"size": spec.size}'
    delete:
      steps:
        - method: DELETE
          path: /widgets/{id}
          accept: [404]
`

const updateBlock = `    update:
      steps:
        - method: PATCH
          path: /widgets/{widget}/size
          when: '"size" in changed'
          body: '{"size": spec.size}'
`

// createBody is the line of the create step that the wait cases extend.
const createBody = `          body: '{"name": spec.name, "size": spec.size}'` + "\n"

// waitBlock makes the create step wait for a task named by its response.
const waitBlock = createBody + `          wait:
            when: has(response.body.task)
            params:
              task: string(response.body.task)
            path: /tasks/{task}
            done: response.body.state == "done"
            failed: response.body.state == "failed"
            message: string(response.body.reason)
            interval: 2s
            timeout: 5m
`

// writeTree writes files relative to a fresh temporary directory and returns it.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// mutate replaces old exactly once, so that a typo in a test case cannot leave the fixture unmodified.
func mutate(t *testing.T, s, old, replacement string) string {
	t.Helper()
	if n := strings.Count(s, old); n != 1 {
		t.Fatalf("fixture contains %q %d times, want exactly once", old, n)
	}
	return strings.Replace(s, old, replacement, 1)
}

// loadPair loads one provider and one resource document.
func loadPair(t *testing.T, provider, resource string) (*Set, error) {
	t.Helper()
	return Load(writeTree(t, map[string]string{"provider.yaml": provider, "resource.yaml": resource}), nil)
}

func TestLoadValid(t *testing.T) {
	set, err := loadPair(t, baseProvider, baseResource)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Resources) != 1 {
		t.Fatalf("got %d resources", len(set.Resources))
	}
	r := set.Resources[0]
	if r.provider == nil || r.provider.Metadata.Name != "acme" || r.endpoint == nil || r.Spec.Operations.Read.Steps[0].path == nil {
		t.Fatal("resource was not resolved against its provider")
	}
	if d := r.Spec.Drift; d.Interval.Duration != 10*time.Minute || d.Policy != DriftReapply {
		t.Fatalf("drift defaults = %+v", d)
	}
	if r.Key() != "acme/widget" || !r.ReadNeedsID() {
		t.Fatalf("Key() = %q, ReadNeedsID() = %v", r.Key(), r.ReadNeedsID())
	}
	for host, want := range map[string]bool{"api.acme.test": true, "api.acme.test.evil.test": false, "xapi.acme.test": false} {
		if got := r.Provider().HostAllowed(host); got != want {
			t.Fatalf("HostAllowed(%q) = %v", host, got)
		}
	}
}

func TestReadNeedsIDFromSpecOnly(t *testing.T) {
	set, err := loadPair(t, baseProvider, mutate(t, baseResource, "path: /widgets/{widget}\n", "path: /widgets/{label}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if set.Resources[0].ReadNeedsID() {
		t.Fatal("a read addressed by spec fields needs no external name")
	}
}

func TestLoadValidVariants(t *testing.T) {
	tests := []struct {
		name               string
		provider, resource string
	}{
		{"header auth", mutate(t, baseProvider, "type: bearer", "type: header\n    header: X-Api-Key"), baseResource},
		{
			"aws auth params",
			mutate(t, baseProvider, "type: bearer", "type: awsSigV4"),
			mutate(t, baseResource, "  headers:\n", "  authParams:\n    service: '\"s3\"'\n    region: '\"eu-west-3\"'\n  headers:\n"),
		},
		{"self-hosted", mutate(t, baseProvider, "  endpoint: https://api.acme.test/v1\n  allowedHosts: ['^api\\.acme\\.test$']\n", "  selfHosted: true\n"), baseResource},
		{"endpoint override", baseProvider, mutate(t, baseResource, "  provider: acme\n", "  provider: acme\n  endpoint: https://{label}.acme.test\n")},
		{"explicit drift", baseProvider, mutate(t, baseResource, "  operations:\n", "  drift:\n    interval: 1m\n    policy: Alert\n  operations:\n")},
		{"wait on a create step", baseProvider, mutate(t, baseResource, createBody, waitBlock)},
		{"no update when immutable", baseProvider, mutate(t, mutate(t, baseResource, updateBlock, ""), "immutable: [name]", "immutable: [name, size]")},
		{
			"secrets in create and update bodies", baseProvider,
			mutate(t, mutate(t, mutate(t, baseResource, "  params:\n", "  secretRefs: [tokenRef]\n  params:\n"),
				`body: '{"name": spec.name, "size": spec.size}'`, `body: '{"name": spec.name, "size": spec.size, "token": secrets.tokenRef}'`),
				`body: '{"size": spec.size}'`, `body: '{"size": spec.size, "token": secrets.tokenRef}'`),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := loadPair(t, tt.provider, tt.resource); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProviderValidation(t *testing.T) {
	tests := []struct{ name, old, replacement, want string }{
		{"api version", "apiVersion: kbridge.io/v1alpha1", "apiVersion: kbridge.io/v9", "apiVersion: must be kbridge.io/v1alpha1"},
		{"name", "name: acme", "name: Acme_", "metadata.name"},
		{"self-hosted with endpoint", "spec:\n  endpoint:", "spec:\n  selfHosted: true\n  endpoint:", "excludes endpoint and allowedHosts"},
		{"plain http", "endpoint: https://", "endpoint: http://", "must start with https://"},
		{"query", "/v1\n", "/v1?x=1\n", "must not contain a query"},
		{"trailing slash", "/v1\n", "/v1/\n", "must not end with /"},
		{"endpoint template", "https://api", "https://{api", "unbalanced braces"},
		{"unanchored host", `'^api\.acme\.test$'`, `'api\.acme\.test'`, "must be anchored"},
		{"host regexp", `'^api\.acme\.test$'`, `'^api(\.acme\.test$'`, "error parsing regexp"},
		{"no host", `allowedHosts: ['^api\.acme\.test$']`, `allowedHosts: []`, "at least one pattern"},
		{"encoding", "encoding: json", "encoding: yaml", "spec.encoding"},
		{"auth type", "type: bearer", "type: magic", "spec.auth.type"},
		{"header name", "type: bearer", "type: header", "spec.auth.header: must be a valid HTTP header name"},
		{"stray header", "type: bearer", "type: bearer\n    header: X-Key", "only allowed with type header"},
		{"rate limit", "rps: 5", "rps: 0", "spec.rateLimit"},
		{"timeout", "timeout: 10s", "timeout: 10m", "spec.timeout"},
		{"retryable", "[429, 503]", "[429, 999]", "invalid HTTP status 999"},
		{"error message syntax", "'has(response.body.message) ? string(response.body.message) : \"\"'", "'1 +'", "spec.errorMessage"},
		{"error message type", "'has(response.body.message) ? string(response.body.message) : \"\"'", "'true'", "result type is bool, want string"},
		{"no endpoint", "  endpoint: https://api.acme.test/v1\n", "", `required because provider "acme" has no endpoint`},
		{"aws auth params", "type: bearer", "type: awsSigV4", "spec.authParams.service: required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadPair(t, mutate(t, baseProvider, tt.old, tt.replacement), baseResource)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestResourceValidation(t *testing.T) {
	tests := []struct{ name, old, replacement, want string }{
		{"unknown provider", "provider: acme", "provider: nope", `unknown provider "nope"`},
		{"group", "group: acme.kbridge.io", "group: acme", "spec.crd.group"},
		{"version", "version: v1alpha1", "version: 1", "spec.crd.version"},
		{"kind", "kind: Widget", "kind: widget", "spec.crd.kind"},
		{"schema", "      type: object\n", "      type: array\n", "spec.crd.schema"},
		{"immutable unknown", "immutable: [name]", "immutable: [nope]", `unknown property "nope"`},
		{"immutable duplicate", "immutable: [name]", "immutable: [name, name]", "duplicate property"},
		{"immutable not identifier", "immutable: [name]", "immutable: [name, foo-bar]", "must be an identifier"},
		{"param name", "    label: spec.name", "    label-x: spec.name", "spec.params.label-x: must be an identifier"},
		{"param id", "    label: spec.name", "    id: spec.name", "spec.params.id: must be an identifier other than id"},
		{"param syntax", "widget: id", "widget: id +", "spec.params.widget"},
		{"param null", "    widget: id\n", "    widget:\n", "spec.params.widget: expression is required"},
		{"param type", "widget: id", "widget: size(spec)", "result type is int, want string"},
		{"header name", "X-Trace: meta.uid", "X Trace: meta.uid", "must be a valid HTTP header name"},
		{"reserved header", "X-Trace: meta.uid", "Authorization: meta.uid", "is reserved for the engine"},
		{"auth params", "  headers:\n", "  authParams:\n    region: '\"x\"'\n  headers:\n", "only allowed with auth type awsSigV4"},
		{"drift interval", "  operations:\n", "  drift:\n    interval: 5s\n  operations:\n", "must be at least 30s"},
		{"drift policy", "  operations:\n", "  drift:\n    policy: Nope\n  operations:\n", "spec.drift.policy"},
		{"no observe", "      observe: '{\"size\": steps.get.body.size}'\n", "", "read.observe: expression is required"},
		{"no id", "      id: string(steps.post.body.id)\n", "", "create.id: expression is required"},
		{"id type", "id: string(steps.post.body.id)", "id: 'steps.post.body.id == 1'", "result type is bool"},
		{"id not a string", "id: string(steps.post.body.id)", "id: 1", "cannot unmarshal"},
		{"no update", updateBlock, "", "required because these fields are mutable: size"},
		{"method", "method: PATCH", "method: FETCH", "must be one of GET"},
		{"relative path", "path: /widgets\n", "path: widgets\n", "must start with /"},
		{"query placeholder", "path: /widgets\n", "path: /widgets?x={label}\n", "placeholders are not allowed in the query"},
		{"path template", "path: /widgets\n", "path: /widgets/{\n", "unbalanced braces"},
		{"unknown placeholder", "path: /widgets/{widget}\n", "path: /widgets/{nope}\n", "unknown placeholder {nope}"},
		{"id during create", "path: /widgets\n", "path: /widgets/{id}\n", "{id} is not available during create"},
		{"body on GET", "          absentOn: [404]\n", "          absentOn: [404]\n          body: '{}'\n", "not allowed with GET"},
		{"form without a body", "          absentOn: [404]\n", "          absentOn: [404]\n          form: true\n", "form: needs a body"},
		{"absentOn outside read", "accept: [404]", "absentOn: [404]", "only allowed in read steps"},
		{"accept status", "accept: [404]", "accept: [42]", "invalid HTTP status 42"},
		{"step name", "name: post", "name: po-st", "must be an identifier"},
		{
			"duplicate step", "          absentOn: [404]\n",
			"          absentOn: [404]\n        - name: get\n          method: GET\n          path: /widgets\n",
			`duplicate step name "get"`,
		},
		{"when type", `when: '"size" in changed'`, `when: '"size"'`, "result type is string, want bool"},
		{
			"no step", "    delete:\n      steps:\n        - method: DELETE\n          path: /widgets/{id}\n          accept: [404]\n",
			"    delete:\n      steps: []\n", "delete.steps: at least one step",
		},
		{"endpoint scheme", "  provider: acme\n", "  provider: acme\n  endpoint: http://x.acme.test\n", "spec.endpoint: must start with https://"},
		{"endpoint id", "  provider: acme\n", "  provider: acme\n  endpoint: https://{id}.acme.test\n", "placeholder {id} must be a param"},
		{"endpoint param", "  provider: acme\n", "  provider: acme\n  endpoint: https://{zone}.acme.test\n", "placeholder {zone} must be a param"},
		{"step header", "          accept: [404]\n", "          accept: [404]\n          headers:\n            Host: '\"x\"'\n", "is reserved for the engine"},
		{"secretRef not identifier", "  params:\n", "  secretRefs: [token-ref]\n  params:\n", "spec.secretRefs[0]: must be an identifier"},
		{"secretRef in schema", "  params:\n", "  secretRefs: [size]\n  params:\n", `"size" is added by kbridge`},
		{"secretRef duplicate", "  params:\n", "  secretRefs: [tokenRef, tokenRef]\n  params:\n", `duplicate field "tokenRef"`},
		{"secrets in observe", `observe: '{"size": steps.get.body.size}'`, `observe: '{"size": secrets.tokenRef}'`, "read.observe: secrets is only available in create and update steps"},
		{"secrets in id", "id: string(steps.post.body.id)", "id: secrets.tokenRef", "create.id: secrets is only available"},
		{"secrets in param", "label: spec.name", "label: secrets.tokenRef", "spec.params.label: secrets is only available"},
		{"secrets in header", "X-Trace: meta.uid", "X-Trace: secrets.tokenRef", "spec.headers.X-Trace: secrets is only available"},
		{"secrets in delete", "          accept: [404]\n", "          accept: [404]\n          when: 'secrets.tokenRef != \"\"'\n", "delete.steps[0].when: secrets is only available"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadPair(t, baseProvider, mutate(t, baseResource, tt.old, tt.replacement))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestWaitValidation(t *testing.T) {
	waiting := mutate(t, baseResource, createBody, waitBlock)
	readWait := "          absentOn: [404]\n          wait:\n            path: /tasks\n            done: 'true'\n            interval: 1s\n            timeout: 1s\n"
	tests := []struct{ name, old, replacement, want string }{
		{"no done", "            done: response.body.state == \"done\"\n", "", "wait.done: expression is required"},
		{"done type", `done: response.body.state == "done"`, `done: '"yes"'`, "wait.done: result type is string, want bool"},
		{"failed type", `failed: response.body.state == "failed"`, `failed: '1'`, "wait.failed: result type is int, want bool"},
		{"message type", "message: string(response.body.reason)", "message: 'true'", "wait.message: result type is bool, want string"},
		{"when type", "when: has(response.body.task)", "when: '1'", "wait.when: result type is int, want bool"},
		{"param type", "task: string(response.body.task)", "task: '1'", "wait.params.task: result type is int, want string"},
		{"param name", "task: string(response.body.task)", "id: string(response.body.task)", "wait.params.id: must be an identifier other than id"},
		{"param of the resource", "task: string(response.body.task)", "label: string(response.body.task)", "wait.params.label: already a param of the resource"},
		{"unknown placeholder", "path: /tasks/{task}", "path: /tasks/{job}", "wait.path: unknown placeholder {job}"},
		{"id during create", "path: /tasks/{task}", "path: /tasks/{id}", "wait.path: {id} is not available during create"},
		{"relative path", "path: /tasks/{task}", "path: tasks/{task}", "wait.path: must start with /"},
		{"no interval", "            interval: 2s\n", "", "wait.interval: must be > 0"},
		{"timeout below the interval", "timeout: 5m", "timeout: 1s", "wait.timeout: must be at least the interval"},
		{"timeout too long", "timeout: 5m", "timeout: 2h", "wait.timeout: must be at least the interval and <= 30m"},
		{"secrets in a poll", "task: string(response.body.task)", "task: secrets.tokenRef", "wait.params.task: secrets is only available"},
		{"secrets in done", `done: response.body.state == "done"`, `done: secrets.tokenRef == ""`, "wait.done: secrets is only available"},
		{"wait in a read step", "          absentOn: [404]\n", readWait, "read.steps[0].wait: not allowed in read steps"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadPair(t, baseProvider, mutate(t, waiting, tt.old, tt.replacement))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestLoadErrors(t *testing.T) {
	second := mutate(t, baseResource, "name: widget", "name: gadget")
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"unknown kind", map[string]string{"x.yaml": "apiVersion: kbridge.io/v1alpha1\nkind: Thing\n"}, `unknown kind "Thing"`},
		{"invalid yaml", map[string]string{"x.yaml": "kind: [\n"}, "x.yaml"},
		{"unknown field", map[string]string{"p.yaml": baseProvider + "  extra: 1\n", "r.yaml": baseResource}, "unknown field"},
		{"unknown resource field", map[string]string{"p.yaml": baseProvider, "r.yaml": baseResource + "  extra: 1\n"}, "unknown field"},
		{"duplicate provider", map[string]string{"a.yaml": baseProvider, "b.yaml": baseProvider, "r.yaml": baseResource}, `provider "acme" already defined`},
		{"duplicate resource", map[string]string{"p.yaml": baseProvider, "a.yaml": baseResource, "b.yml": baseResource}, `resource "acme/widget" already defined`},
		{"duplicate kind", map[string]string{"p.yaml": baseProvider, "a.yaml": baseResource, "b.yaml": second}, "Widget.acme.kbridge.io already served by"},
		{"multiple documents", map[string]string{"p.yaml": "---\n" + baseProvider + "---\n" + baseResource}, "only one YAML document per file"},
		{"no resource", map[string]string{"p.yaml": baseProvider}, "no resource descriptor found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(writeTree(t, tt.files), nil)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestLoadDirectoryChecks(t *testing.T) {
	dir := writeTree(t, map[string]string{"file.yaml": baseProvider})
	if _, err := Load(filepath.Join(dir, "missing"), nil); err == nil || !strings.Contains(err.Error(), "descriptors directory") {
		t.Fatalf("missing directory error = %v", err)
	}
	if _, err := Load(filepath.Join(dir, "file.yaml"), nil); err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Fatalf("file error = %v", err)
	}
}

func TestLoadPermissionErrors(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permissions")
	}
	t.Run("unreadable file", func(t *testing.T) {
		dir := writeTree(t, map[string]string{"p.yaml": baseProvider, "r.yaml": baseResource})
		if err := os.Chmod(filepath.Join(dir, "r.yaml"), 0); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir, nil); err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("unreadable directory", func(t *testing.T) {
		dir := writeTree(t, map[string]string{"p.yaml": baseProvider, "sub/r.yaml": baseResource})
		sub := filepath.Join(dir, "sub")
		if err := os.Chmod(sub, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(sub, 0o700) }) // #nosec G302 -- a directory needs x so that t.TempDir can remove it.
		if _, err := Load(dir, nil); err == nil || !strings.Contains(err.Error(), "read descriptors") {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestLoadSkipsFixturesHiddenAndForeignFiles(t *testing.T) {
	dir := writeTree(t, map[string]string{
		"p.yaml":               baseProvider,
		"r.yaml":               baseResource,
		"README.md":            "not a descriptor",
		"testdata/broken.yaml": "kind: [\n",
		"..2026_12_05/r.yaml":  baseResource,
		".hidden.yaml":         "kind: [\n",
	})
	if _, err := Load(dir, nil); err != nil {
		t.Fatal(err)
	}
}

func TestLoadSelection(t *testing.T) {
	second := mutate(t, mutate(t, baseResource, "name: widget", "name: gadget"), "kind: Widget", "kind: Gadget")
	dir := writeTree(t, map[string]string{"p.yaml": baseProvider, "a.yaml": baseResource, "b.yaml": second})
	set, err := Load(dir, []string{"acme/gadget"})
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Resources) != 1 || set.Resources[0].Metadata.Name != "gadget" {
		t.Fatalf("selected %d resources", len(set.Resources))
	}
	all, err := Load(dir, nil)
	if err != nil || len(all.Resources) != 2 || all.Resources[0].Metadata.Name != "gadget" {
		t.Fatalf("Load(all) = %v, %v; want both resources sorted by key", all, err)
	}
	for _, enabled := range [][]string{{"acme/nope"}, {"acme/widget", "acme/widget"}} {
		if _, err := Load(dir, enabled); err == nil {
			t.Fatalf("Load(%v) succeeded", enabled)
		}
	}
}

const baseTest = `apiVersion: kbridge.io/v1alpha1
kind: ResourceTest
metadata:
  name: widget
spec:
  resource: acme/widget
  config: {region: eu}
  cases:
    - name: read
      operation: read
      id: w1
      calls:
        - expect: {method: GET, path: /v1/widgets/w1}
          respond: {status: 200, body: {size: 1}}
      want: {observed: {size: 1}}
`

func TestLoadResourceTest(t *testing.T) {
	dir := writeTree(t, map[string]string{"provider.yaml": baseProvider, "resource.yaml": baseResource, "tests/widget.yaml": baseTest})
	set, err := Load(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Tests) != 1 || set.Tests[0].Spec.Cases[0].Name != "read" || !strings.HasSuffix(set.Tests[0].source, "widget.yaml") {
		t.Fatalf("tests = %+v", set.Tests)
	}
}

func TestResourceTestValidation(t *testing.T) {
	tests := []struct{ name, old, replacement, want string }{
		{"unknown resource", "resource: acme/widget", "resource: acme/nope", `spec.resource: unknown resource "acme/nope"`},
		{"endpoint", "  config: {region: eu}\n", "  config: {region: eu}\n  endpoint: https://api.acme.test\n", "spec.endpoint: is required for a self-hosted provider, and only for one"},
		{"strict", "  config: {region: eu}\n", "  config: {region: eu}\n  extra: 1\n", "unknown field"},
		{"name", "    - name: read\n", "    - name: ' '\n", "spec.cases[0].name: is required"},
		{"operation", "operation: read", "operation: list", "must be read, create, update, delete, sync or discover"},
		{"changed outside update", "      id: w1\n", "      id: w1\n      changed: [size]\n", "changed and observed only apply to update"},
		{"want id", "want: {observed: {size: 1}}", "want: {id: w1}", "want.id: only applies to create and sync"},
		{"want observed", "operation: read", "operation: delete", "observed and absent only apply to read and sync"},
		{"want changed", "want: {observed: {size: 1}}", "want: {changed: [size]}", "want.changed: only applies to sync"},
		{"secret", "      id: w1\n", "      id: w1\n      secrets: {token: x}\n", "secrets.token: not a secretRefs field of acme/widget"},
		{"method", "method: GET", "method: FETCH", "expect.method: must be one of"},
		{"path", "path: /v1/widgets/w1", "path: widgets", "expect.path: must start with /"},
		{"status", "status: 200", "status: 42", "respond.status: invalid HTTP status 42"},
		{"duplicate", "      want: {observed: {size: 1}}\n", "      want: {observed: {size: 1}}\n    - name: read\n      operation: delete\n", `duplicate case "read"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeTree(t, map[string]string{"provider.yaml": baseProvider, "resource.yaml": baseResource, "widget-test.yaml": mutate(t, baseTest, tt.old, tt.replacement)})
			_, err := Load(dir, nil)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestResourceTestNeedsCases(t *testing.T) {
	dir := writeTree(t, map[string]string{"provider.yaml": baseProvider, "resource.yaml": baseResource,
		"widget-test.yaml": strings.Split(baseTest, "  cases:\n")[0] + "  cases: []\n"})
	if _, err := Load(dir, nil); err == nil || !strings.Contains(err.Error(), "spec.cases: at least one case is required") {
		t.Fatalf("error = %v", err)
	}
}

func TestSplitImmutable(t *testing.T) {
	r := &Resource{Spec: ResourceSpec{CRD: CRD{Immutable: []string{"name"}}}}
	immutable, mutable := r.SplitImmutable([]string{"name", "size", "tags"})
	if !slices.Equal(immutable, []string{"name"}) || !slices.Equal(mutable, []string{"size", "tags"}) {
		t.Fatalf("SplitImmutable() = %v, %v", immutable, mutable)
	}
}

func TestSelfHostedResourceHasNoEndpoint(t *testing.T) {
	provider := mutate(t, baseProvider, "  endpoint: https://api.acme.test/v1\n  allowedHosts: ['^api\\.acme\\.test$']\n", "  selfHosted: true\n")
	resource := mutate(t, baseResource, "  provider: acme\n", "  provider: acme\n  endpoint: https://other.acme.test\n")
	if _, err := loadPair(t, provider, resource); err == nil || !strings.Contains(err.Error(), "the ProviderConfig gives the address") {
		t.Fatalf("error = %v", err)
	}
}
