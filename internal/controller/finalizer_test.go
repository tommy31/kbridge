package controller

import "testing"

// TestDecideDeletion covers each rule of decideDeletion, including the pending creates with and without identifier.
func TestDecideDeletion(t *testing.T) {
	tests := []struct {
		name  string
		facts deletionFacts
		want  deletionAction
	}{
		{"Orphan keeps the object even when it is named",
			deletionFacts{orphan: true, hasName: true}, deletionLeave},
		{"Orphan keeps the object of a pending create",
			deletionFacts{orphan: true, createPending: true, readNeedsID: true}, deletionLeave},
		{"nothing created is released without a request", deletionFacts{}, deletionRelease},
		{"nothing created is released when the read needs no identifier", deletionFacts{readNeedsID: true}, deletionRelease},
		{"refused create is released without a request",
			deletionFacts{createPending: true, readNeedsID: true, createRejected: true}, deletionRelease},
		{"refused create is released when the read needs no identifier",
			deletionFacts{createPending: true, createRejected: true}, deletionRelease},
		{"pending create without identifier is refused when the read needs it",
			deletionFacts{createPending: true, readNeedsID: true}, deletionRefuse},
		{"pending create without identifier is deleted under the name the spec derives, when the read needs no identifier",
			deletionFacts{createPending: true}, deletionDelete},
		{"recorded identifier is deleted", deletionFacts{hasName: true, readNeedsID: true}, deletionDelete},
		{"recorded identifier of a refused create is deleted", deletionFacts{hasName: true, createPending: true, readNeedsID: true, createRejected: true}, deletionDelete},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := decideDeletion(tt.facts); got != tt.want {
				t.Fatalf("decideDeletion() = %v, want %v", got, tt.want)
			}
		})
	}
}
