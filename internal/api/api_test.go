package api

import "testing"

func TestPlural(t *testing.T) {
	for kind, want := range map[string]string{
		"Bucket": "buckets", "Policy": "policies", "Key": "keys", "Address": "addresses",
		"Box": "boxes", "Match": "matches", "Mesh": "meshes", "Waltz": "waltzes", "Y": "ys",
	} {
		if got := Plural(kind); got != want {
			t.Fatalf("Plural(%q) = %q, want %q", kind, got, want)
		}
	}
}

func TestAllows(t *testing.T) {
	if !(ProviderConfigSpec{AllowedNamespaces: []string{"web"}}).Allows("web") {
		t.Fatal("listed namespace refused")
	}
	if (ProviderConfigSpec{AllowedNamespaces: []string{"web"}}).Allows("data") {
		t.Fatal("unlisted namespace allowed")
	}
	if !(ProviderConfigSpec{AllowedNamespaces: []string{AllNamespaces}}).Allows("data") {
		t.Fatal("wildcard refused a namespace")
	}
}

func TestCRDName(t *testing.T) {
	if got := CRDName("Bucket", "s3.aws.kbridge.io"); got != "buckets.s3.aws.kbridge.io" {
		t.Fatalf("CRDName() = %q", got)
	}
	if CRDName(ProviderConfigKind, Group) != ProviderConfigCRD {
		t.Fatalf("ProviderConfigCRD = %q does not follow CRDName", ProviderConfigCRD)
	}
}
