package controller

import (
	"strings"
	"testing"
)

func TestResourceName(t *testing.T) {
	tests := map[string]string{
		"O4s15-RH34-K-WORKER-01": "o4s15-rh34-k-worker-01",
		"my_vm 2":                "my-vm-2",
		"-dns.name.":             "dns.name",
		"___":                    "",
		"a..b":                   "",
		strings.Repeat("a", 300): strings.Repeat("a", 253),
	}
	for in, want := range tests {
		if got := resourceName(in); got != want {
			t.Errorf("resourceName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWorkloadName(t *testing.T) {
	if got := workloadName("pve"); got != "kbridge-discover-pve" {
		t.Fatalf("workloadName(pve) = %q", got)
	}
	long := strings.Repeat("a", 80)
	a, b := workloadName(long), workloadName(long+"b")
	if len(a) != 63 || a == b {
		t.Fatalf("long names %q and %q must be 63 characters and differ", a, b)
	}
}
