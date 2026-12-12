package providertest

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"kbridge/internal/descriptor"
)

// widgetSet loads the widget fixture, an API that assigns identifiers on create.
func widgetSet(t *testing.T) *descriptor.Set {
	t.Helper()
	set, err := descriptor.Load("testdata/widgets", nil)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// get, patch and post build the calls of the widget API.
func get(size float64) descriptor.TestCall {
	return descriptor.TestCall{
		Expect:  descriptor.TestRequest{Method: "GET", Path: "/widgets/w1"},
		Respond: descriptor.TestResponse{Status: 200, Body: map[string]any{"name": "a", "size": size}},
	}
}

func patch(size float64) descriptor.TestCall {
	return descriptor.TestCall{
		Expect:  descriptor.TestRequest{Method: "PATCH", Path: "/widgets/w1", Body: map[string]any{"size": size}},
		Respond: descriptor.TestResponse{Status: 200},
	}
}

func post(body any) descriptor.TestCall {
	return descriptor.TestCall{
		Expect:  descriptor.TestRequest{Method: "POST", Path: "/widgets", Headers: map[string]string{"Authorization": "Bearer " + token}, BodyContains: body},
		Respond: descriptor.TestResponse{Status: 201, Body: `{"id": "w1"}`},
	}
}

func TestRunCases(t *testing.T) {
	spec := map[string]any{"name": "a", "size": int64(2)}
	tests := []struct {
		name string
		c    descriptor.TestCase
		// want is a substring of the failure, or "" for a pass.
		want string
	}{
		{"create", descriptor.TestCase{Operation: descriptor.TestCreate, Spec: spec,
			Calls: []descriptor.TestCall{post(map[string]any{"size": 2.0})}, Want: descriptor.TestWant{ID: "w1"}}, ""},
		{"wrong id", descriptor.TestCase{Operation: descriptor.TestCreate, Spec: spec,
			Calls: []descriptor.TestCall{post(nil)}, Want: descriptor.TestWant{ID: "w2"}}, `id "w1", want "w2"`},
		{"body not contained", descriptor.TestCase{Operation: descriptor.TestCreate, Spec: spec,
			Calls: []descriptor.TestCall{post(map[string]any{"size": 3.0})}}, `does not contain {"size":3}`},
		{"unexpected request", descriptor.TestCase{Operation: descriptor.TestCreate, Spec: spec},
			"unexpected request POST /widgets"},
		{"call not made", descriptor.TestCase{Operation: descriptor.TestRead, Spec: spec, ID: "w1",
			Calls: []descriptor.TestCall{get(2), get(2)}}, "call 2 (GET /widgets/w1) was not made"},
		{"wrong path", descriptor.TestCase{Operation: descriptor.TestRead, Spec: spec, ID: "w2",
			Calls: []descriptor.TestCall{get(2)}}, "path /widgets/w2, want /widgets/w1"},
		{"observed", descriptor.TestCase{Operation: descriptor.TestRead, Spec: spec, ID: "w1",
			Calls: []descriptor.TestCall{get(2)}, Want: descriptor.TestWant{Observed: map[string]any{"name": "a", "size": 3}}},
			`observed {"name":"a","size":2}, want {"name":"a","size":3}`},
		{"sync updates", descriptor.TestCase{Operation: descriptor.TestSync, Spec: spec, ID: "w1",
			Calls: []descriptor.TestCall{get(1), patch(2), get(2)}, Want: descriptor.TestWant{Changed: []string{"size"}}}, ""},
		{"sync wrong body", descriptor.TestCase{Operation: descriptor.TestSync, Spec: spec, ID: "w1",
			Calls: []descriptor.TestCall{get(1), patch(5), get(2)}}, `body {"size":2}, want {"size":5}`},
		{"sync ineffective", descriptor.TestCase{Operation: descriptor.TestSync, Spec: spec, ID: "w1",
			Calls: []descriptor.TestCall{get(1), patch(2), get(1)}}, "still different after the update: size"},
		{"sync immutable", descriptor.TestCase{Operation: descriptor.TestSync, Spec: map[string]any{"name": "b", "size": int64(2)}, ID: "w1",
			Calls: []descriptor.TestCall{get(2)}}, "immutable fields differ: name"},
		{"sync creates", descriptor.TestCase{Operation: descriptor.TestSync, Spec: spec,
			Calls: []descriptor.TestCall{post(nil), get(2)}, Want: descriptor.TestWant{ID: "w1", Changed: []string{}}}, ""},
		{"expected error", descriptor.TestCase{Operation: descriptor.TestDelete, Spec: spec, ID: "w1",
			Calls: []descriptor.TestCall{{Expect: descriptor.TestRequest{Method: "DELETE", Path: "/widgets/w1"}, Respond: descriptor.TestResponse{Status: 409}}},
			Want:  descriptor.TestWant{Error: "409"}}, ""},
		{"error not raised", descriptor.TestCase{Operation: descriptor.TestDelete, Spec: spec, ID: "w1",
			Calls: []descriptor.TestCall{{Expect: descriptor.TestRequest{Method: "DELETE", Path: "/widgets/w1"}, Respond: descriptor.TestResponse{Status: 404}}},
			Want:  descriptor.TestWant{Error: "409"}}, `want one containing "409"`},
		{"unexpected error", descriptor.TestCase{Operation: descriptor.TestRead, Spec: spec, ID: "w1",
			Calls: []descriptor.TestCall{{Expect: descriptor.TestRequest{Method: "GET", Path: "/widgets/w1"}, Respond: descriptor.TestResponse{Status: 500}}}},
			"unexpected error"},
		{"absent", descriptor.TestCase{Operation: descriptor.TestRead, Spec: spec, ID: "w1",
			Calls: []descriptor.TestCall{get(2)}, Want: descriptor.TestWant{Absent: true}}, "want absent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			set := widgetSet(t)
			tt.c.Name = tt.name
			set.Tests = []*descriptor.ResourceTest{{Spec: descriptor.ResourceTestSpec{Resource: "widgets/widget", Cases: []descriptor.TestCase{tt.c}}}}
			results := Run(context.Background(), set, nil)
			if len(results) != 1 {
				t.Fatalf("%d results", len(results))
			}
			err := results[0].Err
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Fatalf("result = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestRunFilter(t *testing.T) {
	set := widgetSet(t)
	cases := []descriptor.TestCase{{Name: "one", Operation: descriptor.TestDelete}, {Name: "two", Operation: descriptor.TestDelete}}
	set.Tests = []*descriptor.ResourceTest{{Spec: descriptor.ResourceTestSpec{Resource: "widgets/widget", Cases: cases}}}
	results := Run(context.Background(), set, regexp.MustCompile(`widget: two$`))
	if len(results) != 1 || results[0].Case != "two" {
		t.Fatalf("results = %+v", results)
	}
}
