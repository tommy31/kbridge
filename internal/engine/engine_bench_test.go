package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"kbridge/internal/descriptor"
	"kbridge/internal/outbound"
)

// benchEndpoint is the address of the radarr instance of the benchmarks, which the request builder checks.
const benchEndpoint = "https://radarr.example.internal/api/v3"

// benchMovie is a radarr movie as the API returns it.
const benchMovie = `{"id":603,"title":"The Matrix","path":"/movies/The Matrix (1999)","rootFolderPath":"/movies/",` +
	`"tmdbId":603,"monitored":true,"minimumAvailability":"released","qualityProfileId":4,"tags":[2,3],` +
	`"year":1999,"runtime":136,"overview":"Set in the 22nd century, the film follows a computer hacker.",` +
	`"images":[{"coverType":"poster","url":"/mediacover/603/poster.jpg"}],"statistics":{"sizeOnDisk":0}}`

// benchReplies are the bodies that the fake sender gives, keyed by method and path, as the radarr tests script them.
var benchReplies = map[string]string{
	"GET /api/v3/movie/603":      benchMovie,
	"GET /api/v3/tag":            `[{"id":1,"label":"kids"},{"id":2,"label":"anime"},{"id":3,"label":"4k"}]`,
	"GET /api/v3/qualityprofile": `[{"id":1,"name":"Any"},{"id":4,"name":"HD-1080p"},{"id":6,"name":"Ultra-HD"}]`,
	"POST /api/v3/movie":         `{"id":603}`,
}

// fakeSender answers every request from benchReplies without a socket, after building the request as the real sender does.
type fakeSender struct{}

// Send builds the request, then returns the scripted body for its method and path.
func (fakeSender) Send(ctx context.Context, r outbound.Request) (outbound.Reply, error) {
	req, err := r.Build(ctx)
	if err != nil {
		return outbound.Reply{}, err
	}
	body, ok := benchReplies[req.Method+" "+req.URL.Path]
	if !ok {
		return outbound.Reply{}, fmt.Errorf("no scripted reply for %s %s", req.Method, req.URL.Path)
	}
	return outbound.Reply{Status: http.StatusOK, Body: []byte(body)}, nil
}

// benchCall returns a call to the radarr movie resource for the given external identifier.
func benchCall(b *testing.B, id string) Call {
	b.Helper()
	set, err := descriptor.Load("../../providers", []string{"radarr/movie"})
	if err != nil {
		b.Fatalf("Load() error = %v", err)
	}
	return Call{
		Resource:    set.Resources[0],
		Credentials: Credentials{Values: map[string]string{"value": "benchmark-key"}},
		Endpoint:    benchEndpoint,
		LimiterKey:  "pc",
		Vars: descriptor.Vars{
			Spec: map[string]any{
				"tmdbId": int64(603), "rootFolder": "/movies/", "qualityProfile": "HD-1080p", "monitored": true,
				"tags": []any{"anime", "4k"},
			},
			Meta: map[string]any{"uid": "3f1c2e7a-0000-0000-0000-000000000001"},
			ID:   id,
		},
	}
}

// BenchmarkEngineRead measures a full read of the radarr movie: three requests, the decoding and the observe projection.
func BenchmarkEngineRead(b *testing.B) {
	e := New(fakeSender{})
	c := benchCall(b, "603")
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := e.Read(ctx, c); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkEngineCreate measures a full create of the radarr movie: two lookups, the creation and the identifier expression.
func BenchmarkEngineCreate(b *testing.B) {
	e := New(fakeSender{})
	c := benchCall(b, "")
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := e.Create(ctx, c); err != nil {
			b.Fatal(err)
		}
	}
}

// benchListBody returns a JSON array of n movie objects shaped like the radarr movie listing.
func benchListBody(b *testing.B, n int) []byte {
	b.Helper()
	var one map[string]any
	if err := json.Unmarshal([]byte(benchMovie), &one); err != nil {
		b.Fatalf("decode fixture: %v", err)
	}
	items := make([]map[string]any, n)
	for i := range items {
		item := make(map[string]any, len(one))
		for k, v := range one {
			item[k] = v
		}
		item["id"] = i + 1
		item["tmdbId"] = 1000 + i
		items[i] = item
	}
	raw, err := json.Marshal(items)
	if err != nil {
		b.Fatalf("encode fixture: %v", err)
	}
	return raw
}

// BenchmarkDecodeJSON measures the decoding of a listing of 200 objects, about the size of a large library response.
func BenchmarkDecodeJSON(b *testing.B) {
	raw := benchListBody(b, 200)
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := Decode(descriptor.EncodingJSON, raw); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkChangedFields measures the comparison of a desired state with an observed object of the same shape.
func BenchmarkChangedFields(b *testing.B) {
	var observed map[string]any
	if err := json.Unmarshal([]byte(benchMovie), &observed); err != nil {
		b.Fatalf("decode fixture: %v", err)
	}
	desired := map[string]any{
		"tmdbId": float64(603), "rootFolder": "/movies/", "monitored": false,
		"minimumAvailability": "inCinemas", "tags": []any{"anime", "4k"}, "qualityProfile": "HD-1080p",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = ChangedFields(desired, observed)
	}
}
