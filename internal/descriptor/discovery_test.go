package descriptor

import (
	"strings"
	"testing"
)

// discoveryBlock lists the widgets and builds a spec from each.
const discoveryBlock = `  discovery:
    steps:
      - name: list
        method: GET
        path: /widgets
    items: 'steps.list.body.items.map(w, {"name": w.name})'
    id: 'string(spec.name)'
    forProvider: '{"name": spec.name, "size": observed.size}'
    name: 'spec.name'
`

func TestLoadDiscovery(t *testing.T) {
	set, err := loadPair(t, baseProvider, baseResource+discoveryBlock)
	if err != nil {
		t.Fatal(err)
	}
	d := set.Resources[0].Spec.Discovery
	if d == nil || len(d.Steps) != 1 || d.Items == nil || d.ForProvider == nil || d.Steps[0].PathTemplate() == nil {
		t.Fatalf("discovery = %+v", d)
	}
}

func TestDiscoveryValidation(t *testing.T) {
	tests := []struct{ name, old, replacement, want string }{
		{"no step", "    steps:\n      - name: list\n        method: GET\n        path: /widgets\n", "    steps: []\n", "spec.discovery.steps: at least one step"},
		{"no items", "    items: 'steps.list.body.items.map(w, {\"name\": w.name})'\n", "", "spec.discovery.items: expression is required"},
		{"no forProvider", "    forProvider: '{\"name\": spec.name, \"size\": observed.size}'\n", "", "spec.discovery.forProvider: expression is required"},
		{"id type", "id: 'string(spec.name)'", "id: '1'", "spec.discovery.id: result type is int"},
		{"name type", "name: 'spec.name'", "name: 'true'", "spec.discovery.name: result type is bool"},
		{"items syntax", "items: 'steps.list.body.items.map(w, {\"name\": w.name})'", "items: 'steps.('", "spec.discovery.items"},
		{"id placeholder", "path: /widgets\n", "path: /widgets/{id}\n", "{id} is not available during discovery"},
		{"spec placeholder", "path: /widgets\n", "path: /widgets/{label}\n", "placeholder {label} reads spec, which only the listing steps of a scope have"},
		{"unknown placeholder", "path: /widgets\n", "path: /widgets/{nope}\n", "unknown placeholder {nope}"},
		{"absentOn", "path: /widgets\n", "path: /widgets\n        absentOn: [404]\n", "only allowed in read steps"},
		{"wait", "path: /widgets\n", "path: /widgets\n        wait:\n          path: /tasks\n          done: 'true'\n          interval: 2s\n          timeout: 1m\n", "not allowed in discovery steps"},
		{"secrets in items", "items: 'steps.list.body.items.map(w, {\"name\": w.name})'", "items: '[secrets.x]'", "spec.discovery.items: secrets is only available"},
		{"endpoint scheme", "  discovery:\n", "  discovery:\n    endpoint: http://api.acme.test\n", "spec.discovery.endpoint: must start with https://"},
		{"endpoint id", "  discovery:\n", "  discovery:\n    endpoint: https://{widget}.acme.test\n", "placeholder {widget} reads id"},
		{"endpoint spec without scope", "  discovery:\n", "  discovery:\n    endpoint: https://{label}.acme.test\n", "placeholder {label} reads spec"},
		{"scope without items", "  discovery:\n", "  discovery:\n    scope: {}\n", "spec.discovery.scope.items: expression is required"},
		{"scope step with spec", "  discovery:\n", "  discovery:\n    scope:\n      steps:\n        - name: zones\n          method: GET\n          path: /zones/{label}\n      items: '[{}]'\n", "spec.discovery.scope.steps[0].path: placeholder {label} reads spec"},
		{"scope step wait", "  discovery:\n", "  discovery:\n    scope:\n      steps:\n        - method: GET\n          path: /zones\n          wait:\n            path: /tasks\n            done: 'true'\n            interval: 2s\n            timeout: 1m\n      items: '[{}]'\n", "scope.steps[0].wait: not allowed in discovery steps"},
		{"secrets in scope", "  discovery:\n", "  discovery:\n    scope:\n      items: '[secrets.x]'\n", "spec.discovery.scope.items: secrets is only available"},
		{"secrets in step", "path: /widgets\n", "path: /widgets\n        when: 'secrets.x != \"\"'\n", "spec.discovery.steps[0].when: secrets is only available"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadPair(t, baseProvider, baseResource+mutate(t, discoveryBlock, tt.old, tt.replacement))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestLoadDiscoveryScope(t *testing.T) {
	scoped := mutate(t, discoveryBlock, "  discovery:\n", "  discovery:\n    endpoint: https://{label}.acme.test\n    scope:\n      items: '[{\"name\": \"a\"}]'\n")
	scoped = mutate(t, scoped, "path: /widgets\n", "path: /widgets/{label}\n")
	set, err := loadPair(t, baseProvider, baseResource+scoped)
	if err != nil {
		t.Fatal(err)
	}
	if d := set.Resources[0].Spec.Discovery; d.EndpointTemplate() == nil || d.Scope == nil {
		t.Fatalf("discovery = %+v", d)
	}
	selfHosted := mutate(t, baseProvider, "  endpoint: https://api.acme.test/v1\n  allowedHosts: ['^api\\.acme\\.test$']\n", "  selfHosted: true\n")
	withEndpoint := mutate(t, discoveryBlock, "  discovery:\n", "  discovery:\n    endpoint: https://api.acme.test\n")
	if _, err := loadPair(t, selfHosted, baseResource+withEndpoint); err == nil || !strings.Contains(err.Error(), "not allowed for a self-hosted provider") {
		t.Fatalf("self-hosted discovery endpoint error = %v", err)
	}
}

func TestDiscoverTestCaseValidation(t *testing.T) {
	const test = `apiVersion: kbridge.io/v1alpha1
kind: ResourceTest
metadata:
  name: widget
spec:
  resource: acme/widget
  cases:
    - name: case
      operation: OP
      EXTRA
      calls: []
      want: WANT
`
	tests := []struct{ name, resource, op, extra, want, error string }{
		{"discover without discovery", baseResource, "discover", "", "{}", "acme/widget describes no discovery"},
		{"discover with spec", baseResource + discoveryBlock, "discover", "spec: {name: a}", "{}", "spec and id do not apply to discover"},
		{"discovered on read", baseResource + discoveryBlock, "read", "", "{discovered: [{id: a}]}", "want.discovered: only applies to discover"},
		{"valid", baseResource + discoveryBlock, "discover", "", "{discovered: [{id: a}]}", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := strings.NewReplacer("OP", tt.op, "EXTRA", tt.extra, "WANT", tt.want).Replace(test)
			_, err := Load(writeTree(t, map[string]string{"p.yaml": baseProvider, "r.yaml": tt.resource, "t.yaml": doc}), nil)
			if (tt.error == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.error)) {
				t.Fatalf("error = %v, want %q", err, tt.error)
			}
		})
	}
}
