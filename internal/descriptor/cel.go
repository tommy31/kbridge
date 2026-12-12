package descriptor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/common/types/traits"
	"cel.dev/cel-go/ext"
)

const (
	// costLimit caps the work of one evaluation so that a descriptor cannot stall the controller.
	costLimit = 1_000_000
	// interruptEvery is the number of comprehension iterations between two context checks.
	interruptEvery = 100
)

// Expr is a CEL expression, compiled once at load time.
type Expr struct {
	Source  string
	program cel.Program
	vars    []string
}

// uses reports whether the expression reads the named variable.
func (e *Expr) uses(name string) bool {
	return slices.Contains(e.vars, name)
}

// UnmarshalJSON reads the expression source from a JSON string.
func (e *Expr) UnmarshalJSON(b []byte) error {
	return json.Unmarshal(b, &e.Source)
}

// Vars are the values an expression can read.
type Vars struct {
	Spec     map[string]any
	Meta     map[string]any
	ID       string
	Config   map[string]string
	Steps    map[string]any
	Observed map[string]any
	Changed  []string
	Response map[string]any
	// Secrets holds the values of the secretRefs fields; only create and update steps read it.
	Secrets map[string]string
}

// activation exposes vars to CEL with every variable defined, so expressions never hit a missing variable.
func (v Vars) activation() map[string]any {
	return map[string]any{
		"spec":     nonNil(v.Spec),
		"meta":     nonNil(v.Meta),
		"id":       v.ID,
		"config":   nonNil(v.Config),
		"steps":    nonNil(v.Steps),
		"observed": nonNil(v.Observed),
		"changed":  append([]string{}, v.Changed...),
		"response": nonNil(v.Response),
		"secrets":  nonNil(v.Secrets),
	}
}

// nonNil returns m, or an empty map when m is nil.
func nonNil[V any](m map[string]V) map[string]V {
	if m == nil {
		return map[string]V{}
	}
	return m
}

// newEnv builds the CEL environment shared by every descriptor expression.
func newEnv() (*cel.Env, error) {
	dynMap := cel.MapType(cel.StringType, cel.DynType)
	return cel.NewEnv(
		cel.Variable("spec", dynMap),
		cel.Variable("meta", dynMap),
		cel.Variable("id", cel.StringType),
		cel.Variable("config", dynMap),
		cel.Variable("steps", dynMap),
		cel.Variable("observed", dynMap),
		cel.Variable("changed", cel.ListType(cel.StringType)),
		cel.Variable("response", dynMap),
		cel.Variable("secrets", cel.MapType(cel.StringType, cel.StringType)),
		cel.OptionalTypes(),
		ext.Strings(),
		ext.Lists(),
		ext.TwoVarComprehensions(),
		cel.Function("toList", cel.Overload("toList_dyn",
			[]*cel.Type{cel.DynType}, cel.ListType(cel.DynType), cel.UnaryBinding(toList))),
		cel.Function("urlEncode", cel.Overload("urlEncode_string",
			[]*cel.Type{cel.StringType}, cel.StringType, cel.UnaryBinding(urlEncode))),
		cel.Function("urlDecode", cel.Overload("urlDecode_string",
			[]*cel.Type{cel.StringType}, cel.StringType, cel.UnaryBinding(urlDecode))),
		cel.Function("merge", cel.Overload("merge_map_map",
			[]*cel.Type{dynMap, dynMap}, dynMap, cel.BinaryBinding(merge))),
	)
}

// urlEncode percent-encodes a value for the APIs that take one inside a body field, as Proxmox VE does for SSH keys.
func urlEncode(v ref.Val) ref.Val {
	// A space must read as %20, because such APIs do not decode the + of form encoding.
	return types.String(strings.ReplaceAll(url.QueryEscape(string(v.(types.String))), "+", "%20"))
}

// urlDecode reverses urlEncode and keeps a literal +, which other writers leave unencoded.
func urlDecode(v ref.Val) ref.Val {
	out, err := url.PathUnescape(string(v.(types.String)))
	if err != nil {
		return types.NewErr("urlDecode: %v", err)
	}
	return types.String(out)
}

// merge lets an update send back the fields of an object that the spec does not manage, with those it manages on top.
func merge(base, patch ref.Val) ref.Val {
	out := map[ref.Val]ref.Val{}
	for _, m := range []ref.Val{base, patch} {
		mapper, ok := m.(traits.Mapper)
		if !ok {
			return types.NewErr("merge: got %s, want a map", m.Type().TypeName())
		}
		for it := mapper.Iterator(); it.HasNext() == types.True; {
			k := it.Next()
			out[k] = mapper.Get(k)
		}
	}
	return types.NewRefValMap(types.DefaultTypeAdapter, out)
}

// toList lets an expression iterate over an XML element, which decodes as a single value when it is not repeated.
func toList(v ref.Val) ref.Val {
	switch v.(type) {
	case traits.Lister:
		return v
	case types.Null:
		return types.NewDynamicList(types.DefaultTypeAdapter, []ref.Val{})
	}
	return types.NewDynamicList(types.DefaultTypeAdapter, []ref.Val{v})
}

// compile type-checks e against env, requires a result assignable to want, and keeps the program.
func compile(env *cel.Env, e *Expr, want *cel.Type) error {
	ast, iss := env.Compile(e.Source)
	if iss.Err() != nil {
		return iss.Err()
	}
	if out := ast.OutputType(); !out.IsExactType(cel.DynType) && !want.IsAssignableType(out) {
		return fmt.Errorf("result type is %s, want %s", out, want)
	}
	prg, err := env.Program(ast, cel.CostLimit(costLimit), cel.InterruptCheckFrequency(interruptEvery))
	if err != nil {
		return err
	}
	e.program = prg
	for _, ref := range ast.NativeRep().ReferenceMap() {
		if ref.Name != "" {
			e.vars = append(e.vars, ref.Name)
		}
	}
	return nil
}

// Eval runs the expression under ctx and returns its result as JSON-compatible Go values.
func (e *Expr) Eval(ctx context.Context, vars Vars) (any, error) {
	out, _, err := e.program.ContextEval(ctx, vars.activation())
	if err != nil {
		return nil, fmt.Errorf("evaluate %q: %w", e.Source, err)
	}
	return native(out)
}

// EvalString runs an expression that must yield a string.
func (e *Expr) EvalString(ctx context.Context, vars Vars) (string, error) {
	v, err := e.Eval(ctx, vars)
	if err != nil {
		return "", err
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("evaluate %q: got %T, want string", e.Source, v)
	}
	return s, nil
}

// EvalBool runs an expression that must yield a boolean.
func (e *Expr) EvalBool(ctx context.Context, vars Vars) (bool, error) {
	v, err := e.Eval(ctx, vars)
	if err != nil {
		return false, err
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("evaluate %q: got %T, want bool", e.Source, v)
	}
	return b, nil
}

// native converts a CEL value into JSON-compatible Go values.
func native(v ref.Val) (any, error) {
	switch val := v.(type) {
	case types.Null:
		return nil, nil
	case types.Bool:
		return bool(val), nil
	case types.Int:
		return int64(val), nil
	case types.Uint:
		return uint64(val), nil
	case types.Double:
		return float64(val), nil
	case types.String:
		return string(val), nil
	case traits.Mapper:
		return nativeMap(val)
	case traits.Lister:
		return nativeList(val)
	}
	return nil, fmt.Errorf("unsupported result type %s", v.Type().TypeName())
}

// nativeMap converts a CEL map with string keys.
func nativeMap(m traits.Mapper) (any, error) {
	out := map[string]any{}
	for it := m.Iterator(); it.HasNext() == types.True; {
		k := it.Next()
		key, ok := k.(types.String)
		if !ok {
			return nil, fmt.Errorf("map key %v is not a string", k.Value())
		}
		v, err := native(m.Get(k))
		if err != nil {
			return nil, err
		}
		out[string(key)] = v
	}
	return out, nil
}

// nativeList converts a CEL list.
func nativeList(l traits.Lister) (any, error) {
	n, _ := l.Size().(types.Int)
	out := make([]any, 0, int(n))
	for i := types.Int(0); i < n; i++ {
		v, err := native(l.Get(i))
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}
