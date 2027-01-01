package descriptor

import (
	"fmt"

	"cel.dev/cel-go/cel"
)

// validateDiscovery checks the listing calls and compiles the expressions that turn their results into managed resources.
func (r *Resource) validateDiscovery(env *cel.Env, p *problems) {
	d := r.Spec.Discovery
	if d == nil {
		return
	}
	const path = "spec.discovery"
	if d.Endpoint != "" {
		if r.provider != nil && r.provider.Spec.SelfHosted {
			p.add(path+".endpoint", "not allowed for a self-hosted provider, whose ProviderConfig gives the address")
		}
		d.endpoint = p.endpoint(path+".endpoint", d.Endpoint)
	}
	if d.Scope != nil {
		if len(d.Scope.Steps) > 0 {
			p.steps(env, path+".scope.steps", d.Scope.Steps, false)
		}
		p.noWait(path+".scope.steps", d.Scope.Steps)
		p.requireExpr(env, path+".scope.items", d.Scope.Items, cel.DynType)
	}
	p.steps(env, path+".steps", d.Steps, false)
	p.noWait(path+".steps", d.Steps)
	p.requireExpr(env, path+".items", d.Items, cel.DynType)
	p.expr(env, path+".id", d.ID, cel.StringType)
	p.requireExpr(env, path+".forProvider", d.ForProvider, cel.DynType)
	p.expr(env, path+".name", d.Name, cel.StringType)
}

// noWait rejects waits, because listing starts no asynchronous work.
func (p *problems) noWait(path string, steps []Step) {
	for i := range steps {
		if steps[i].Wait != nil {
			p.add(fmt.Sprintf("%s[%d].wait", path, i), "not allowed in discovery steps")
		}
	}
}

// checkDiscoveryPath allows only the params that a listing call can fill: never id, and spec only within a scope.
func (r *Resource) checkDiscoveryPath(p *problems, at string, t *Template, spec bool) {
	for _, name := range t.Params() {
		param, isParam := r.Spec.Params[name]
		switch {
		case name == "id":
			p.add(at, "{id} is not available during discovery")
		case !isParam:
			p.add(at, "unknown placeholder {%s}", name)
		case param.uses("id"):
			p.add(at, "placeholder {%s} reads id, which discovery does not have", name)
		case param.uses("spec") && !spec:
			p.add(at, "placeholder {%s} reads spec, which only the listing steps of a scope have", name)
		}
	}
}
