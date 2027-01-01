package controller

import (
	"testing"

	"kbridge/internal/descriptor"
)

// TestDecideEnsure covers each rule of decideEnsure, including the combinations of a pending create, a refused create
// and an adopt lookup that found nothing.
func TestDecideEnsure(t *testing.T) {
	tests := []struct {
		name  string
		facts ensureFacts
		want  ensureAction
	}{
		{"object that this resource did not create is refused", ensureFacts{exists: true}, ensureRefuseExisting},
		{"object that an interrupted create left is adopted", ensureFacts{exists: true, createPending: true}, ensureAdopt},
		{"known object needs nothing", ensureFacts{exists: true, hasID: true}, ensureNothing},
		{"pending create without identifier is resumed", ensureFacts{createPending: true, readNeedsID: true}, ensureResumeCreate},
		{"pending create without identifier and without a read by identifier is created again",
			ensureFacts{createPending: true}, ensureCreate},
		{"pending create whose create was refused is created again",
			ensureFacts{createPending: true, readNeedsID: true, createRejected: true}, ensureCreate},
		{"pending create whose adopt lookup found nothing is created again",
			ensureFacts{createPending: true, readNeedsID: true, lookupEmpty: true}, ensureCreate},
		{"no pending create creates the object", ensureFacts{readNeedsID: true}, ensureCreate},
		{"pending create with identifier, not yet visible, waits",
			ensureFacts{hasID: true, createPending: true, neverSynced: true}, ensureWaitVisible},
		{"new object that the API does not show yet waits", ensureFacts{hasID: true, neverSynced: true, policy: descriptor.DriftReapply}, ensureWaitVisible},
		{"object deleted outside is recreated under Reapply", ensureFacts{hasID: true, policy: descriptor.DriftReapply}, ensureRecreate},
		{"object deleted outside is left deleted under Alert", ensureFacts{hasID: true, policy: descriptor.DriftAlert}, ensureLeaveDeleted},
		{"object deleted outside is left deleted under Ignore", ensureFacts{hasID: true, policy: descriptor.DriftIgnore}, ensureLeaveDeleted},
		// A refused create leaves the pending mark, and nothing kbridge sent created the object that appears afterwards
		// under the spec name. This case is reachable only when the read does not need the identifier.
		{"object that appears after a refused create is refused",
			ensureFacts{exists: true, createPending: true, createRejected: true}, ensureRefuseExisting},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := decideEnsure(tt.facts); got != tt.want {
				t.Fatalf("decideEnsure() = %v, want %v", got, tt.want)
			}
		})
	}
}
