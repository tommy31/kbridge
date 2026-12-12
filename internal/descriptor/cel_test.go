package descriptor

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"cel.dev/cel-go/cel"
)

// mustCompile compiles src in the descriptor environment or fails the test.
func mustCompile(t *testing.T, src string, want *cel.Type) *Expr {
	t.Helper()
	env, err := newEnv()
	if err != nil {
		t.Fatal(err)
	}
	e := &Expr{Source: src}
	if err := compile(env, e, want); err != nil {
		t.Fatalf("compile %q: %v", src, err)
	}
	return e
}

func TestEval(t *testing.T) {
	vars := Vars{
		Spec:   map[string]any{"name": "b", "size": int64(3), "tags": map[string]any{"a": "1"}},
		Meta:   map[string]any{"uid": "u-1"},
		ID:     "ext-1",
		Config: map[string]string{"accountId": "acc"},
		Steps: map[string]any{"get": map[string]any{
			"status": int64(200), "body": map[string]any{"items": []any{"x", "y"}},
		}},
		Changed: []string{"size"},
	}
	tests := []struct {
		name, src string
		want      any
	}{
		{"string", `spec.name + "-" + id`, "b-ext-1"},
		{"int", `spec.size + 1`, int64(4)},
		{"uint", `1u`, uint64(1)},
		{"double", `1.5`, 1.5},
		{"bool", `"size" in changed`, true},
		{"null", `null`, nil},
		{"map", `{"n": spec.name}`, map[string]any{"n": "b"}},
		{"list", `steps.get.body.items`, []any{"x", "y"}},
		{"optional entry absent", `{"a": 1, ?"b": spec.?missing}`, map[string]any{"a": int64(1)}},
		{"optional entry present", `{?"n": spec.?name}`, map[string]any{"n": "b"}},
		{"toList single", `toList("x")`, []any{"x"}},
		{"toList list", `toList(steps.get.body.items)`, []any{"x", "y"}},
		{"toList null", `toList(null)`, []any{}},
		{"urlEncode", `urlEncode("ssh-ed25519 AAAA+b/c= me@host\n")`, "ssh-ed25519%20AAAA%2Bb%2Fc%3D%20me%40host%0A"},
		{"urlDecode", `urlDecode("ssh-ed25519%20AAAA+b%2Fc%3D%20me@host%0A")`, "ssh-ed25519 AAAA+b/c= me@host\n"},
		{"merge overrides and keeps", `merge({"a": 1, "b": {"x": 1}}, {"b": {"y": 2}, "c": 3})`, map[string]any{"a": int64(1), "b": map[string]any{"y": int64(2)}, "c": int64(3)}},
		{"merge decoded body", `merge(steps.get.body, {"name": "new"}).name`, "new"},
		{"transformMapEntry", `[{"k": "a", "v": "1"}].transformMapEntry(i, e, {e.k: e.v})`, map[string]any{"a": "1"}},
		{"transformList on map", `spec.tags.transformList(k, v, k + "=" + v)`, []any{"a=1"}},
		{"strings extension", `"ABC".lowerAscii()`, "abc"},
		{"config", `config.accountId`, "acc"},
		{"meta", `meta.uid`, "u-1"},
		{"unset maps are empty", `size(observed) == 0 && size(response) == 0`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := mustCompile(t, tt.src, cel.DynType).Eval(context.Background(), vars)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestCompileErrors(t *testing.T) {
	env, err := newEnv()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		src  string
		want *cel.Type
		err  string
	}{
		{`1 +`, cel.DynType, "Syntax error"},
		{`"x"`, cel.BoolType, "result type is string, want bool"},
		{`unknown_var`, cel.DynType, "undeclared reference"},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			err := compile(env, &Expr{Source: tt.src}, tt.want)
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Fatalf("compile(%q) error = %v, want %q", tt.src, err, tt.err)
			}
		})
	}
}

func TestEvalErrors(t *testing.T) {
	digits := "[0,1,2,3,4,5,6,7,8,9]"
	nested := func(depth int) string {
		src := "0"
		for i := 0; i < depth; i++ {
			src = digits + ".map(x" + strings.Repeat("x", i) + ", " + src + ")"
		}
		return src
	}
	tests := []struct {
		name, src, err string
	}{
		{"missing key", `spec.missing.x`, "no such key"},
		{"unsupported scalar", `timestamp("2026-01-01T00:00:00Z")`, "unsupported result type"},
		{"unsupported in list", `[duration("1s")]`, "unsupported result type"},
		{"unsupported in map", `{"a": duration("1s")}`, "unsupported result type"},
		{"non string key", `{1: "a"}`, "is not a string"},
		{"cost limit", nested(7), "cost limit exceeded"},
		{"urlDecode of a broken escape", `urlDecode("%zz")`, "urlDecode"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := mustCompile(t, tt.src, cel.DynType).Eval(context.Background(), Vars{})
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Fatalf("Eval(%q) error = %v, want %q", tt.src, err, tt.err)
			}
		})
	}
	t.Run("cancelled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := mustCompile(t, nested(3), cel.DynType).Eval(ctx, Vars{}); err == nil {
			t.Fatal("Eval() with a cancelled context succeeded")
		}
	})
}

func TestEvalTyped(t *testing.T) {
	ctx := context.Background()
	if s, err := mustCompile(t, `"a"`, cel.StringType).EvalString(ctx, Vars{}); err != nil || s != "a" {
		t.Fatalf("EvalString() = %q, %v", s, err)
	}
	if b, err := mustCompile(t, `true`, cel.BoolType).EvalBool(ctx, Vars{}); err != nil || !b {
		t.Fatalf("EvalBool() = %v, %v", b, err)
	}
	if _, err := mustCompile(t, `spec.n`, cel.StringType).EvalString(ctx, Vars{Spec: map[string]any{"n": int64(1)}}); err == nil {
		t.Fatal("EvalString() accepted an int")
	}
	if _, err := mustCompile(t, `spec.n`, cel.BoolType).EvalBool(ctx, Vars{Spec: map[string]any{"n": "x"}}); err == nil {
		t.Fatal("EvalBool() accepted a string")
	}
	if _, err := mustCompile(t, `spec.missing`, cel.StringType).EvalString(ctx, Vars{}); err == nil {
		t.Fatal("EvalString() hid an evaluation error")
	}
	if _, err := mustCompile(t, `spec.missing`, cel.BoolType).EvalBool(ctx, Vars{}); err == nil {
		t.Fatal("EvalBool() hid an evaluation error")
	}
}
