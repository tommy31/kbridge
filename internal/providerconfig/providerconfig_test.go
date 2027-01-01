package providerconfig

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
)

// providerConfigObject builds a ProviderConfig with the given name, provider and spec fields.
func providerConfigObject(name string, spec map[string]any) *unstructured.Unstructured {
	pc := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	pc.SetGroupVersionKind(api.ProviderConfigGVK)
	pc.SetName(name)
	pc.SetResourceVersion("1")
	return pc
}

// cloudflareSpec is a valid ProviderConfig spec for the cloudflare provider in the namespace web.
func cloudflareSpec(secret string) map[string]any {
	return map[string]any{
		"provider":          "cloudflare",
		"allowedNamespaces": []any{"web"},
		"credentials":       map[string]any{"source": api.SourceSecret, "secretRef": map[string]any{"name": secret}},
	}
}

func TestResolve(t *testing.T) {
	set, err := descriptor.Load("../../providers", []string{"cloudflare/r2-bucket"})
	if err != nil {
		t.Fatal(err)
	}
	res := set.Resources[0]
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "cf", Namespace: "kbridge"}, Data: map[string][]byte{"token": []byte("tok")}}
	spec := cloudflareSpec("cf")
	withSpec := func(key string, value any) map[string]any {
		s := map[string]any{}
		for k, v := range spec {
			s[k] = v
		}
		s[key] = value
		return s
	}
	cfgs := fake.NewClientBuilder().WithObjects(secret,
		providerConfigObject("cf", spec),
		providerConfigObject("aws", map[string]any{"provider": "aws", "allowedNamespaces": []any{"web"}}),
		providerConfigObject("other-ns", withSpec("allowedNamespaces", []any{"other"})),
		providerConfigObject("bad", map[string]any{"allowedNamespaces": "web"}),
		providerConfigObject("no-secret", cloudflareSpec("nope")),
		providerConfigObject("endpoint", withSpec("endpoint", "https://example.test")),
	).Build()
	r := NewResolver(cfgs, cfgs, "kbridge", time.Minute)

	tests := []struct {
		name, pc, namespace string
		kind                Kind
		want                string
	}{
		{"not found", "missing", "web", KindProviderConfig, `ProviderConfig "missing" not found`},
		{"decode error", "bad", "web", KindProviderConfig, "decode ProviderConfig"},
		{"other provider", "aws", "web", KindProviderConfig, `ProviderConfig "aws" is for provider "aws", not "cloudflare"`},
		{"namespace refused", "other-ns", "web", KindProviderConfig, `ProviderConfig "other-ns" does not allow namespace "web"`},
		{"endpoint on a fixed address", "endpoint", "web", KindProviderConfig, `ProviderConfig "endpoint" sets endpoint`},
		{"secret missing", "no-secret", "web", KindCredentials, "secret kbridge/nope not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := r.Resolve(context.Background(), res, tt.pc, tt.namespace)
			var perr *Error
			if err == nil || !strings.Contains(err.Error(), tt.want) || !errors.As(err, &perr) || perr.Kind != tt.kind {
				t.Fatalf("Resolve() = %v, want %q of kind %d", err, tt.want, tt.kind)
			}
		})
	}

	got, err := r.Resolve(context.Background(), res, "cf", "web")
	if err != nil {
		t.Fatal(err)
	}
	if got.Call.Credentials.Values["token"] != "tok" || got.Call.LimiterKey != "cf" || got.Call.Resource != res || got.Spec.Provider != "cloudflare" {
		t.Fatalf("Resolve() = %+v", got)
	}
}

// TestResolveForgetsDeletedProviderConfig checks that the credentials of a ProviderConfig are dropped once it is gone.
func TestResolveForgetsDeletedProviderConfig(t *testing.T) {
	set, err := descriptor.Load("../../providers", []string{"cloudflare/r2-bucket"})
	if err != nil {
		t.Fatal(err)
	}
	res := set.Resources[0]
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "cf", Namespace: "kbridge"}, Data: map[string][]byte{"token": []byte("tok")}}
	pc := providerConfigObject("cf", cloudflareSpec("cf"))
	cfgs := fake.NewClientBuilder().WithObjects(secret, pc).Build()
	r := NewResolver(cfgs, cfgs, "kbridge", time.Minute)
	ctx := context.Background()
	if _, err := r.Resolve(ctx, res, "cf", "web"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.creds.entries["cf"]; !ok {
		t.Fatal("the credentials of a live ProviderConfig were not cached")
	}
	if err := cfgs.Delete(ctx, pc); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Resolve(ctx, res, "cf", "web"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("Resolve() after the deletion = %v, want not found", err)
	}
	if _, ok := r.creds.entries["cf"]; ok {
		t.Fatal("the credentials of a deleted ProviderConfig stayed in memory")
	}
}

func TestResolveUnreadableConfig(t *testing.T) {
	set, err := descriptor.Load("../../providers", []string{"cloudflare/r2-bucket"})
	if err != nil {
		t.Fatal(err)
	}
	r := NewResolver(failingReader{}, fake.NewClientBuilder().Build(), "kbridge", time.Minute)
	if _, err := r.Resolve(context.Background(), set.Resources[0], "cf", "web"); err == nil || errors.As(err, new(*Error)) {
		t.Fatalf("Resolve() = %v, want the read error unchanged", err)
	}
}

// failingReader fails every read with a transport error.
type failingReader struct{ client.Reader }

// Get fails the read.
func (failingReader) Get(context.Context, client.ObjectKey, client.Object, ...client.GetOption) error {
	return errors.New("connection refused")
}

func TestSetCondition(t *testing.T) {
	pc := providerConfigObject("cf", cloudflareSpec("cf"))
	pc.SetGeneration(3)
	if err := SetCondition(pc, api.ConditionDiscovered, false, "Failed", strings.Repeat("x", maxMessage+10)); err != nil {
		t.Fatal(err)
	}
	if err := SetCondition(pc, api.ConditionDiscovered, true, "Complete", "done"); err != nil {
		t.Fatal(err)
	}
	conds, _, _ := unstructured.NestedSlice(pc.Object, "status", "conditions")
	if len(conds) != 1 {
		t.Fatalf("conditions = %v, want one", conds)
	}
	c := conds[0].(map[string]any)
	if c["status"] != "True" || c["reason"] != "Complete" || c["message"] != "done" || c["observedGeneration"] != int64(3) {
		t.Fatalf("condition = %v", c)
	}
}

func TestSetConditionTruncatesMessage(t *testing.T) {
	pc := providerConfigObject("cf", cloudflareSpec("cf"))
	if err := SetCondition(pc, api.ConditionDiscovered, false, "Failed", strings.Repeat("x", maxMessage+10)); err != nil {
		t.Fatal(err)
	}
	conds, _, _ := unstructured.NestedSlice(pc.Object, "status", "conditions")
	if msg := conds[0].(map[string]any)["message"].(string); len(msg) != maxMessage {
		t.Fatalf("message has %d bytes, want %d", len(msg), maxMessage)
	}
}

func TestSetConditionRejectsBadStatus(t *testing.T) {
	pc := providerConfigObject("cf", cloudflareSpec("cf"))
	pc.Object["status"] = "broken"
	if err := SetCondition(pc, api.ConditionDiscovered, true, "Complete", ""); err == nil {
		t.Fatal("SetCondition() accepted a status that is not an object")
	}
}
