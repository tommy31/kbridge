package gen

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
)

var update = flag.Bool("update", false, "rewrite the golden files")

const golden = "testdata/manifests.golden.yaml"

// shipped loads the repository descriptors.
func shipped(t *testing.T) *descriptor.Set {
	t.Helper()
	set, err := descriptor.Load("../../providers", nil)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func TestManifestsGolden(t *testing.T) {
	objs, err := Manifests(shipped(t), Options{Namespace: "kbridge-system", ServiceAccount: "kbridge"})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := Write(&buf, objs); err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile(golden, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Fatalf("generated manifests differ from %s; run: go test ./internal/gen -update", golden)
	}
	for _, needle := range []string{
		"name: buckets.s3.aws.kbridge.io",
		"name: providerconfigs.kbridge.io",
		"has(oldSelf.region) == has(self.region)",
		"- buckets.r2.cloudflare.kbridge.io",
		"name: storages.storage.proxmox.kbridge.io",
		"rule: self.type != 'dir' || has(self.path)",
	} {
		if !strings.Contains(buf.String(), needle) {
			t.Fatalf("manifests miss %q", needle)
		}
	}
}

func TestManifestsRequireOptions(t *testing.T) {
	if _, err := Manifests(shipped(t), Options{Namespace: "kbridge-system"}); err == nil {
		t.Fatal("Manifests() without a service account succeeded")
	}
}

func TestImmutableRulesEscapeReservedWords(t *testing.T) {
	rules := immutableRules([]string{"namespace"})
	if len(rules) != 1 || !strings.Contains(rules[0].Rule, "self.__namespace__") {
		t.Fatalf("rules = %+v", rules)
	}
}

// failingWriter rejects every write.
type failingWriter struct{}

// Write always fails.
func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestWriteError(t *testing.T) {
	if err := Write(failingWriter{}, []runtime.Object{providerConfigCRD()}); err == nil {
		t.Fatal("Write() ignored a writer error")
	}
}

func TestUIManifestsOnlyRead(t *testing.T) {
	set := shipped(t)
	objs, err := UIManifests(set, Options{Namespace: "kbridge", ServiceAccount: "kbridge-ui"})
	if err != nil {
		t.Fatal(err)
	}
	role, ok := objs[0].(*rbacv1.ClusterRole)
	if !ok {
		t.Fatalf("first object = %T, want the ClusterRole", objs[0])
	}
	granted := map[string]bool{}
	for _, rule := range role.Rules {
		for _, verb := range rule.Verbs {
			if verb != "get" && verb != "list" {
				t.Errorf("the interface may %s %v", verb, rule.Resources)
			}
		}
		for _, resource := range rule.Resources {
			granted[resource+"."+rule.APIGroups[0]] = true
		}
	}
	for _, r := range set.Resources {
		if name := api.CRDName(r.Spec.CRD.Kind, r.Spec.CRD.Group); !granted[name] {
			t.Errorf("the interface cannot read %s", name)
		}
	}
	if granted["secrets."] || len(granted) != len(set.Resources)+2 {
		t.Errorf("the interface may read %v, want the managed resources, the ProviderConfigs and the CRDs", granted)
	}
	if _, err := UIManifests(set, Options{}); err == nil {
		t.Error("UIManifests() without a service account succeeded")
	}
}
