package engine

import (
	"maps"
	"reflect"
	"slices"
)

// ChangedFields returns the top-level keys present in both desired and observed whose values
// differ. A field the spec leaves unset is not managed; a field observe omits is not comparable.
func ChangedFields(desired, observed map[string]any) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(desired)) {
		if o, ok := observed[k]; ok && !Equal(desired[k], o) {
			out = append(out, k)
		}
	}
	return out
}

// Equal compares JSON values, treating integers and floats of the same value as equal.
func Equal(a, b any) bool {
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, x := range av {
			if y, ok := bv[k]; !ok || !Equal(x, y) {
				return false
			}
		}
		return true
	case []any:
		bv, ok := b.([]any)
		return ok && len(av) == len(bv) && !slices.ContainsFunc(indexes(av), func(i int) bool { return !Equal(av[i], bv[i]) })
	}
	if x, ok := number(a); ok {
		y, ok := number(b)
		return ok && x == y
	}
	return reflect.DeepEqual(a, b)
}

// indexes returns the indexes of a list.
func indexes(l []any) []int {
	out := make([]int, len(l))
	for i := range l {
		out[i] = i
	}
	return out
}

// number converts JSON numeric values to float64.
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case int64:
		return float64(n), true
	case int:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}
