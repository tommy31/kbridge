package descriptor

import (
	"context"
	"encoding/json"
	"testing"

	"cel.dev/cel-go/common/types"
)

// benchTags, benchProfiles and benchGet are the bodies that the radarr movie steps return, as the tests of that provider give them.
const (
	benchTags     = `[{"id":1,"label":"kids"},{"id":2,"label":"anime"},{"id":3,"label":"4k"}]`
	benchProfiles = `[{"id":1,"name":"Any"},{"id":4,"name":"HD-1080p"},{"id":6,"name":"Ultra-HD"}]`
	benchGet      = `{"id":603,"title":"The Matrix","path":"/movies/The Matrix (1999)","rootFolderPath":"/movies/",` +
		`"tmdbId":603,"monitored":true,"minimumAvailability":"released","qualityProfileId":4,"tags":[2,3],` +
		`"year":1999,"runtime":136,"overview":"Set in the 22nd century, the film follows a computer hacker.",` +
		`"images":[{"coverType":"poster","url":"/mediacover/603/poster.jpg"}],"statistics":{"sizeOnDisk":0}}`
)

// benchResource loads the enabled resources of the shipped providers and returns the one with the given key.
func benchResource(b *testing.B, key string, enabled ...string) *Resource {
	b.Helper()
	set, err := Load("../../providers", enabled)
	if err != nil {
		b.Fatalf("Load() error = %v", err)
	}
	for _, r := range set.Resources {
		if r.Key() == key {
			return r
		}
	}
	b.Fatalf("resource %s not loaded", key)
	return nil
}

// benchJSON decodes a JSON fixture into the form the engine gives to expressions.
func benchJSON(b *testing.B, raw string) any {
	b.Helper()
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		b.Fatalf("decode fixture: %v", err)
	}
	return v
}

// benchMovieVars returns the variables of a radarr movie create, with the spec of a movie and the tag and profile lookups.
func benchMovieVars(b *testing.B) Vars {
	b.Helper()
	return Vars{
		Spec: map[string]any{
			"tmdbId": int64(603), "rootFolder": "/movies/", "qualityProfile": "HD-1080p", "monitored": true,
			"tags": []any{"anime", "4k"}, "addOptions": map[string]any{"monitor": "movieAndCollection"},
		},
		Meta: map[string]any{"uid": "3f1c2e7a-0000-0000-0000-000000000001"},
		Steps: map[string]any{
			"tags":     map[string]any{"body": benchJSON(b, benchTags)},
			"profiles": map[string]any{"body": benchJSON(b, benchProfiles)},
		},
	}
}

// BenchmarkExprEvalParam measures the evaluation of a string parameter expression of the unifi network descriptor.
func BenchmarkExprEvalParam(b *testing.B) {
	expr := benchResource(b, "unifi/network", "unifi/network").Spec.Params["site"]
	vars := Vars{Config: map[string]string{"siteId": "5f2c8a1e0b3d4c0012ab34cd"}}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := expr.EvalString(ctx, vars); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkExprEvalBody measures the evaluation of the body of the radarr movie creation, which builds a map from the lookups.
func BenchmarkExprEvalBody(b *testing.B) {
	r := benchResource(b, "radarr/movie", "radarr/movie")
	steps := r.Spec.Operations.Create.Steps
	expr := steps[len(steps)-1].Body
	vars := benchMovieVars(b)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := expr.Eval(ctx, vars); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkExprEvalObserve measures the observe projection of the radarr movie read over a decoded response.
func BenchmarkExprEvalObserve(b *testing.B) {
	r := benchResource(b, "radarr/movie", "radarr/movie")
	expr := r.Spec.Operations.Read.Observe
	vars := Vars{
		Spec: map[string]any{"tmdbId": int64(603), "rootFolder": "/movies", "qualityProfile": "HD-1080p", "tags": []any{"anime"}},
		Steps: map[string]any{
			"get":      map[string]any{"body": benchJSON(b, benchGet)},
			"tags":     map[string]any{"body": benchJSON(b, benchTags)},
			"profiles": map[string]any{"body": benchJSON(b, benchProfiles)},
		},
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := expr.Eval(ctx, vars); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkVarsActivation measures the activation map that every evaluation builds from Vars.
func BenchmarkVarsActivation(b *testing.B) {
	vars := benchMovieVars(b)
	vars.Changed = []string{"monitored", "tags"}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = vars.activation()
	}
}

// BenchmarkNative measures the copy of an observed map from CEL values into Go values.
func BenchmarkNative(b *testing.B) {
	observed := benchJSON(b, benchGet).(map[string]any)
	val := types.DefaultTypeAdapter.NativeToValue(observed)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := native(val); err != nil {
			b.Fatal(err)
		}
	}
}
