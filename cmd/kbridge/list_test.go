package main

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"kbridge/internal/inventory"
)

// crd returns the CRD of a managed resource kind; an empty provider gives one without the provider label.
func crd(provider, group, kind string) *apiextv1.CustomResourceDefinition {
	c := &apiextv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: strings.ToLower(kind) + "s." + group},
		Spec: apiextv1.CustomResourceDefinitionSpec{
			Group:    group,
			Names:    apiextv1.CustomResourceDefinitionNames{Kind: kind, ListKind: kind + "List", Plural: strings.ToLower(kind) + "s"},
			Versions: []apiextv1.CustomResourceDefinitionVersion{{Name: "v1alpha0"}, {Name: "v1alpha1", Storage: true}},
		},
	}
	if provider != "" {
		c.Labels = map[string]string{inventory.LabelProvider: provider}
	}
	return c
}

// managed returns a managed resource of the given group and kind, at v1alpha1.
func managed(group, kind, namespace, name string, content map[string]any) *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: content}
	u.SetGroupVersionKind(schema.GroupVersionKind{Group: group, Version: "v1alpha1", Kind: kind})
	u.SetNamespace(namespace)
	u.SetName(name)
	return u
}

// resourcesClient returns a client that holds two kinds of two providers, and the ProviderConfig CRD.
func resourcesClient(t *testing.T) client.Reader {
	t.Helper()
	scheme, err := newScheme()
	if err != nil {
		t.Fatal(err)
	}
	synced := managed("dns.unifi.kbridge.io", "Record", "web", "nas", map[string]any{
		"spec": map[string]any{"providerConfigRef": "unifi-home"},
		"status": map[string]any{"conditions": []any{
			"not a condition",
			map[string]any{"type": "Ready", "status": "True", "reason": "Available"},
			map[string]any{"type": "Synced", "status": "True", "reason": "Synced"},
		}},
	})
	synced.SetAnnotations(map[string]string{"kbridge.io/external-name": "id-1"})
	pending := managed("dns.unifi.kbridge.io", "Record", "arr", "radarr", map[string]any{
		"spec": map[string]any{"providerConfigRef": "unifi-home"},
		"status": map[string]any{"conditions": []any{
			map[string]any{"type": "Synced", "status": "False", "reason": "CreatePending"},
			map[string]any{"type": "Ready", "status": "Unknown"},
		}},
	})
	bucket := managed("s3.aws.kbridge.io", "Bucket", "web", "assets", map[string]any{"spec": map[string]any{"providerConfigRef": "aws-prod"}})
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		crd("unifi", "dns.unifi.kbridge.io", "Record"),
		crd("aws", "s3.aws.kbridge.io", "Bucket"),
		crd("", "kbridge.io", "ProviderConfig"),
		synced, pending, bucket,
	).Build()
}

func TestListManaged(t *testing.T) {
	c := resourcesClient(t)
	cases := []struct {
		name string
		opts resourcesOptions
		want []string
	}{
		{"every provider and namespace, sorted", resourcesOptions{}, []string{"aws/Bucket/web/assets", "unifi/Record/arr/radarr", "unifi/Record/web/nas"}},
		{"one provider", resourcesOptions{provider: "unifi"}, []string{"unifi/Record/arr/radarr", "unifi/Record/web/nas"}},
		{"one namespace", resourcesOptions{namespace: "web"}, []string{"aws/Bucket/web/assets", "unifi/Record/web/nas"}},
		{"a provider without resources", resourcesOptions{provider: "cloudflare"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			list, err := listManaged(context.Background(), c, tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range list {
				got = append(got, r.Provider+"/"+r.Kind+"/"+r.Namespace+"/"+r.Name)
			}
			if strings.Join(got, " ") != strings.Join(tc.want, " ") {
				t.Errorf("listManaged() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestListManagedColumns(t *testing.T) {
	list, err := listManaged(context.Background(), resourcesClient(t), resourcesOptions{provider: "unifi"})
	if err != nil {
		t.Fatal(err)
	}
	pending, synced := list[0], list[1]
	if synced.ProviderConfig != "unifi-home" || synced.Ready != "True" || synced.Synced != "True" || synced.ExternalName != "id-1" {
		t.Errorf("synced resource = %+v", synced)
	}
	// A condition that is not True shows its reason; one without a reason shows its status alone.
	if pending.Synced != "False (CreatePending)" || pending.Ready != "Unknown" || pending.ExternalName != "" {
		t.Errorf("pending resource = %+v", pending)
	}
	bucket, err := listManaged(context.Background(), resourcesClient(t), resourcesOptions{provider: "aws"})
	if err != nil {
		t.Fatal(err)
	}
	if bucket[0].Ready != "-" || bucket[0].Synced != "-" {
		t.Errorf("resource without status = %+v", bucket[0])
	}
}

func TestListManagedWithoutKbridge(t *testing.T) {
	scheme, err := newScheme()
	if err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(crd("", "kbridge.io", "ProviderConfig")).Build()
	if _, err := listManaged(context.Background(), c, resourcesOptions{}); err == nil || !strings.Contains(err.Error(), "no kbridge CRD") {
		t.Errorf("listManaged() error = %v, want the missing CRD error", err)
	}
}

func TestPrintManaged(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	var out bytes.Buffer
	list := []managedResource{
		{Provider: "unifi", Kind: "Record", Namespace: "web", Name: "nas", ProviderConfig: "unifi-home", Ready: "True", Synced: "True", ExternalName: "id-1", Created: now.Add(-3 * time.Hour)},
		{Provider: "unifi", Kind: "Record", Namespace: "arr", Name: "radarr", ProviderConfig: "unifi-home", Ready: "-", Synced: "False (CreatePending)", Created: now.Add(-10 * time.Minute)},
	}
	if err := printManaged(&out, list, now); err != nil {
		t.Fatal(err)
	}
	want := `PROVIDER   KIND     NAMESPACE   NAME     PROVIDERCONFIG   READY   SYNCED                  EXTERNAL-NAME   AGE
unifi      Record   web         nas      unifi-home       True    True                    id-1            3h
unifi      Record   arr         radarr   unifi-home       -       False (CreatePending)   -               10m
`
	if out.String() != want {
		t.Errorf("printManaged() =\n%s\nwant\n%s", out.String(), want)
	}
	out.Reset()
	if err := printManaged(&out, nil, now); err != nil || out.String() != "No managed resource found.\n" {
		t.Errorf("printManaged(nil) = %q, %v", out.String(), err)
	}
}

func TestResourcesErrors(t *testing.T) {
	t.Setenv("KUBECONFIG", t.TempDir()+"/absent")
	t.Setenv("HOME", t.TempDir())
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"positional argument", []string{"unifi"}, "unexpected arguments"},
		{"unknown flag", []string{"--nope"}, "flag provided but not defined"},
		{"no kubeconfig", nil, "kubernetes client configuration"},
		{"missing kubeconfig file", []string{"--kubeconfig", t.TempDir() + "/absent"}, "kubernetes client configuration"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := resources(context.Background(), tc.args, io.Discard, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("resources(%v) error = %v, want %q", tc.args, err, tc.want)
			}
		})
	}
}

// providersClient returns a client that holds two ProviderConfigs, one of them with discovery.
func providersClient(t *testing.T) client.Reader {
	t.Helper()
	scheme, err := newScheme()
	if err != nil {
		t.Fatal(err)
	}
	unifi := managed("kbridge.io", "ProviderConfig", "", "unifi-home", map[string]any{
		"spec": map[string]any{
			"provider": "unifi", "endpoint": "https://192.0.2.1/api", "allowedNamespaces": []any{"web", "arr"},
			"discovery": map[string]any{"mode": "Continuous", "namespace": "web"},
		},
		"status": map[string]any{"conditions": []any{map[string]any{"type": "Discovered", "status": "False", "reason": "Incomplete"}}},
	})
	aws := managed("kbridge.io", "ProviderConfig", "", "aws-prod", map[string]any{
		"spec": map[string]any{"provider": "aws", "allowedNamespaces": []any{"*"}},
	})
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(unifi, aws).Build()
}

func TestListProviderConfigs(t *testing.T) {
	c := providersClient(t)
	all, err := listProviderConfigs(context.Background(), c, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Name != "aws-prod" || all[1].Name != "unifi-home" {
		t.Fatalf("listProviderConfigs() = %+v, want aws-prod then unifi-home", all)
	}
	if aws := all[0]; aws.Provider != "aws" || aws.Endpoint != "" || aws.Namespaces != "*" || aws.Discovery != "" || aws.Discovered != "-" {
		t.Errorf("ProviderConfig without endpoint nor discovery = %+v", aws)
	}
	if unifi := all[1]; unifi.Endpoint != "https://192.0.2.1/api" || unifi.Namespaces != "web,arr" || unifi.Discovery != "Continuous" || unifi.Discovered != "False (Incomplete)" {
		t.Errorf("ProviderConfig with discovery = %+v", unifi)
	}
	one, err := listProviderConfigs(context.Background(), c, "unifi")
	if err != nil || len(one) != 1 || one[0].Name != "unifi-home" {
		t.Errorf("listProviderConfigs(unifi) = %+v, %v", one, err)
	}
	none, err := listProviderConfigs(context.Background(), c, "proxmox")
	if err != nil || len(none) != 0 {
		t.Errorf("listProviderConfigs(proxmox) = %+v, %v", none, err)
	}
}

func TestListProviderConfigsRejectsAMalformedSpec(t *testing.T) {
	scheme, err := newScheme()
	if err != nil {
		t.Fatal(err)
	}
	broken := managed("kbridge.io", "ProviderConfig", "", "broken", map[string]any{"spec": map[string]any{"provider": int64(3)}})
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(broken).Build()
	if _, err := listProviderConfigs(context.Background(), c, ""); err == nil || !strings.Contains(err.Error(), "ProviderConfig broken") {
		t.Errorf("listProviderConfigs() error = %v, want it to name the ProviderConfig", err)
	}
}

func TestPrintProviderConfigs(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	var out bytes.Buffer
	list := []providerConfig{
		{Name: "aws-prod", Provider: "aws", Namespaces: "*", Discovered: "-", Created: now.Add(-48 * time.Hour)},
		{Name: "unifi-home", Provider: "unifi", Endpoint: "https://192.0.2.1/api", Namespaces: "web,arr", Discovery: "Continuous", Discovered: "True", Created: now.Add(-time.Hour)},
	}
	if err := printProviderConfigs(&out, list, now); err != nil {
		t.Fatal(err)
	}
	want := `NAME         PROVIDER   ENDPOINT                NAMESPACES   DISCOVERY    DISCOVERED   AGE
aws-prod     aws        -                       *            -            -            2d
unifi-home   unifi      https://192.0.2.1/api   web,arr      Continuous   True         60m
`
	if out.String() != want {
		t.Errorf("printProviderConfigs() =\n%s\nwant\n%s", out.String(), want)
	}
	out.Reset()
	if err := printProviderConfigs(&out, nil, now); err != nil || out.String() != "No ProviderConfig found.\n" {
		t.Errorf("printProviderConfigs(nil) = %q, %v", out.String(), err)
	}
}

func TestProvidersErrors(t *testing.T) {
	t.Setenv("KUBECONFIG", t.TempDir()+"/absent")
	t.Setenv("HOME", t.TempDir())
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"positional argument": {[]string{"unifi"}, "unexpected arguments"},
		"no kubeconfig":       {nil, "kubernetes client configuration"},
	} {
		t.Run(name, func(t *testing.T) {
			err := providerConfigs(context.Background(), tc.args, io.Discard, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("providerConfigs(%v) error = %v, want %q", tc.args, err, tc.want)
			}
		})
	}
}

func TestListDispatch(t *testing.T) {
	t.Setenv("KUBECONFIG", t.TempDir()+"/absent")
	t.Setenv("HOME", t.TempDir())
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no subject lists the managed resources":      {[]string{"--namespace", "web"}, "kubernetes client configuration"},
		"providers takes its own flags":               {[]string{"providers", "--namespace", "web"}, "flag provided but not defined: -namespace"},
		"providers reaches the cluster":               {[]string{"providers", "--provider", "unifi"}, "kubernetes client configuration"},
		"an unknown subject names the two that exist": {[]string{"buckets"}, `unknown subject "buckets"`},
	} {
		t.Run(name, func(t *testing.T) {
			err := list(context.Background(), tc.args, io.Discard, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("list(%v) error = %v, want %q", tc.args, err, tc.want)
			}
		})
	}
}
