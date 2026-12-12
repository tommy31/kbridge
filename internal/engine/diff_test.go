package engine

import (
	"reflect"
	"testing"
)

func TestChangedFields(t *testing.T) {
	desired := map[string]any{
		"size": int64(3), "name": "a", "tags": map[string]any{"a": "1"}, "list": []any{int64(1)}, "unobserved": "x",
	}
	observed := map[string]any{
		"size": float64(3), "name": "b", "tags": map[string]any{"a": "1", "b": "2"}, "list": []any{1.0}, "extra": "y",
	}
	if got := ChangedFields(desired, observed); !reflect.DeepEqual(got, []string{"name", "tags"}) {
		t.Fatalf("ChangedFields() = %v", got)
	}
}

func TestEqual(t *testing.T) {
	tests := []struct {
		a, b any
		want bool
	}{
		{int64(1), 1.0, true},
		{uint64(1), int64(1), true},
		{"1", int64(1), false},
		{map[string]any{"a": int64(1)}, map[string]any{"a": 1.0}, true},
		{map[string]any{"a": int64(1)}, map[string]any{"b": int64(1)}, false},
		{map[string]any{"a": int64(1)}, "a", false},
		{[]any{"a", "b"}, []any{"a", "b"}, true},
		{[]any{"a", "b"}, []any{"b", "a"}, false},
		{[]any{"a"}, "a", false},
		{nil, nil, true},
		{true, false, false},
	}
	for _, tt := range tests {
		if got := Equal(tt.a, tt.b); got != tt.want {
			t.Fatalf("Equal(%#v, %#v) = %v", tt.a, tt.b, got)
		}
	}
}
