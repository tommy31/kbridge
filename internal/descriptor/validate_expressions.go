package descriptor

import (
	"maps"
	"slices"

	"cel.dev/cel-go/cel"
)

// exprMap compiles every expression of m; null entries are rejected.
func (p *problems) exprMap(env *cel.Env, path string, m map[string]*Expr, want *cel.Type) {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		p.requireExpr(env, path+"."+k, m[k], want)
	}
}

// requireExpr compiles a mandatory expression.
func (p *problems) requireExpr(env *cel.Env, path string, e *Expr, want *cel.Type) {
	if e == nil {
		p.add(path, "expression is required")
		return
	}
	p.expr(env, path, e, want)
}

// expr compiles an optional expression.
func (p *problems) expr(env *cel.Env, path string, e *Expr, want *cel.Type) {
	if e == nil {
		return
	}
	if err := compile(env, e, want); err != nil {
		p.add(path, "%v", err)
	}
}
