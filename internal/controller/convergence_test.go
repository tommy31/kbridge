package controller

import (
	"testing"

	"kbridge/internal/descriptor"
)

// TestDecideDrift covers the drift rules: a spec change is applied without a report, and a drift is reverted only
// under Reapply or after a spec change.
func TestDecideDrift(t *testing.T) {
	tests := []struct {
		name    string
		intent  bool
		policy  descriptor.DriftPolicy
		drifted bool
		want    driftStep
	}{
		{"no difference does nothing", false, descriptor.DriftReapply, false, driftStep{}},
		{"no difference after a spec change does nothing", true, descriptor.DriftAlert, false, driftStep{}},
		{"spec change is applied without a report", true, descriptor.DriftAlert, true, driftStep{revert: true}},
		{"spec change under Ignore is applied", true, descriptor.DriftIgnore, true, driftStep{revert: true}},
		{"drift under Reapply is reported and reverted", false, descriptor.DriftReapply, true, driftStep{report: true, revert: true}},
		{"drift under Alert is reported and left", false, descriptor.DriftAlert, true, driftStep{report: true}},
		{"drift under Ignore is left, and the report itself stays silent", false, descriptor.DriftIgnore, true, driftStep{report: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := decideDrift(tt.intent, tt.policy, tt.drifted); got != tt.want {
				t.Fatalf("decideDrift() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestDecideVerdict covers the Synced state of each drift and whether the object counts as drifted.
func TestDecideVerdict(t *testing.T) {
	tests := []struct {
		name      string
		policy    descriptor.DriftPolicy
		immutable bool
		mutable   bool
		want      driftVerdict
		drifted   bool
	}{
		{"in sync", descriptor.DriftReapply, false, false, verdictInSync, false},
		{"mutable drift under Alert is alerted", descriptor.DriftAlert, false, true, verdictAlerted, true},
		{"mutable drift under Ignore is ignored", descriptor.DriftIgnore, false, true, verdictIgnored, false},
		{"immutable drift is drift under Reapply", descriptor.DriftReapply, true, false, verdictImmutable, true},
		{"immutable drift is drift under Alert", descriptor.DriftAlert, true, false, verdictImmutable, true},
		{"immutable drift is not drift under Ignore", descriptor.DriftIgnore, true, false, verdictImmutable, false},
		{"immutable drift wins over mutable drift", descriptor.DriftAlert, true, true, verdictImmutable, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, drifted := decideVerdict(tt.policy, tt.immutable, tt.mutable)
			if got != tt.want || drifted != tt.drifted {
				t.Fatalf("decideVerdict() = %v, %v, want %v, %v", got, drifted, tt.want, tt.drifted)
			}
		})
	}
}
