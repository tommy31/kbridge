package controller

import (
	"testing"

	"k8s.io/apimachinery/pkg/types"

	"kbridge/internal/engine"
)

// TestCheckAdoptable covers each refusal of an adopt annotation that cannot identify an object of the spec.
func TestCheckAdoptable(t *testing.T) {
	spec := map[string]any{"name": "Remux"}
	tests := []struct {
		name     string
		listable bool
		fields   []string
		wantErr  bool
	}{
		{"no field is refused", true, nil, true},
		{"a kind that cannot list its objects is refused", false, []string{"name"}, true},
		{"a field that the spec does not set is refused", true, []string{"name", "year"}, true},
		{"fields of the spec are accepted", true, []string{"name"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkAdoptable("radarr/customformat", tt.listable, tt.fields, spec)
			if (err != nil) != tt.wantErr {
				t.Fatalf("checkAdoptable() = %v, want an error: %v", err, tt.wantErr)
			}
			if err != nil && reasonOf(err) != reasonAdoption {
				t.Fatalf("checkAdoptable() reason = %q, want %q", reasonOf(err), reasonAdoption)
			}
		})
	}
}

// TestPickAdoptable covers the adoption of the one match, and the refusal of a guess when several objects match.
func TestPickAdoptable(t *testing.T) {
	fields := []string{"name"}
	if id, err := pickAdoptable(nil, fields); id != "" || err != nil {
		t.Fatalf("pickAdoptable(no match) = %q, %v", id, err)
	}
	if id, err := pickAdoptable([]string{"7"}, fields); id != "7" || err != nil {
		t.Fatalf("pickAdoptable(one match) = %q, %v", id, err)
	}
	if _, err := pickAdoptable([]string{"7", "9"}, fields); err == nil || reasonOf(err) != reasonAdoption {
		t.Fatalf("pickAdoptable(two matches) = %v, want %s", err, reasonAdoption)
	}
}

// TestDecideMatch covers how a lookup treats a listed object, given the reading that the index holds of it.
func TestDecideMatch(t *testing.T) {
	spec := map[string]any{"name": "Remux"}
	match := reading{keep: true, found: engine.Discovered{ID: "7", ForProvider: map[string]any{"name": "Remux"}}}
	other := reading{keep: true, found: engine.Discovered{ID: "9", ForProvider: map[string]any{"name": "WEB"}}}
	notDescribable := reading{}
	tests := []struct {
		name  string
		fresh bool
		rd    reading
		want  matchStep
	}{
		{"object without a fresh reading is read", false, match, matchRead},
		{"expired match is read again", false, match, matchRead},
		{"fresh non-match is skipped", true, other, matchSkip},
		{"fresh object that cannot be described is skipped", true, notDescribable, matchSkip},
		{"fresh match is confirmed by a read", true, match, matchConfirm},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := decideMatch(tt.fresh, tt.rd, spec, []string{"name"}); got != tt.want {
				t.Fatalf("decideMatch() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestJudgeClaim covers what another managed resource says about the objects of an adoption.
func TestJudgeClaim(t *testing.T) {
	ns := func(name string) types.NamespacedName { return types.NamespacedName{Namespace: "media", Name: name} }
	self := claim{key: ns("remux"), providerConfig: "radarr", spec: map[string]any{"name": "Remux"}}
	tests := []struct {
		name  string
		other claim
		want  adoptionClaim
	}{
		{"the resource itself is ignored", claim{key: ns("remux"), providerConfig: "radarr", externalName: "7", spec: self.spec}, claimIgnored},
		{"a resource without a recorded identifier is ignored", claim{key: ns("pending"), providerConfig: "radarr", spec: self.spec}, claimIgnored},
		{"a resource of another ProviderConfig is ignored", claim{key: ns("other"), providerConfig: "radarr-4k", externalName: "9", spec: self.spec}, claimIgnored},
		{"a resource with the identity fields of this one is a conflict", claim{key: ns("web"), providerConfig: "radarr", externalName: "7", spec: self.spec}, claimConflict},
		{"a resource with other identity fields takes its object", claim{key: ns("web"), providerConfig: "radarr", externalName: "7", spec: map[string]any{"name": "WEB"}}, claimTaken},
		{"a resource whose spec cannot be read takes its object", claim{key: ns("web"), providerConfig: "radarr", externalName: "7"}, claimTaken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := judgeClaim(self, tt.other, []string{"name"}); got != tt.want {
				t.Fatalf("judgeClaim() = %v, want %v", got, tt.want)
			}
		})
	}
}
