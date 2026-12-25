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

func TestDiscoveryDefaults(t *testing.T) {
	var d DiscoverySpec
	if d.IntervalOrDefault() != DefaultDiscoveryInterval || d.DriftPolicyOrDefault() != "Alert" || d.DeletionPolicyOrDefault() != DeletionOrphan || !d.Includes("any") {
		t.Fatalf("defaults of %+v are wrong", d)
	}
	d = DiscoverySpec{Interval: "2m", DriftPolicy: "Reapply", DeletionPolicy: DeletionDelete, Resources: []string{"vm"}}
	if d.IntervalOrDefault().String() != "2m0s" || d.DriftPolicyOrDefault() != "Reapply" || d.DeletionPolicyOrDefault() != DeletionDelete || d.Includes("other") || !d.Includes("vm") {
		t.Fatalf("settings of %+v are ignored", d)
	}
	d.Exclude = []DiscoveryExclusion{{Resource: "vm", ExternalNames: []string{"100"}}}
	if !d.Excludes("vm", "100") || d.Excludes("vm", "101") || d.Excludes("storage", "100") {
		t.Fatalf("exclusions of %+v are wrong", d)
	}
	if (DiscoverySpec{Interval: "5s"}).IntervalOrDefault() != DefaultDiscoveryInterval {
		t.Fatal("an interval below the minimum must fall back to the default")
	}
}
