package descriptor

import (
	"fmt"
	"maps"
	"slices"

	"cel.dev/cel-go/cel"
)

// checkAuthParams compiles the auth parameters and checks the ones the provider scheme needs.
func (r *Resource) checkAuthParams(env *cel.Env, p *problems) {
	p.exprMap(env, "spec.authParams", r.Spec.AuthParams, cel.StringType)
	if r.provider == nil {
		return
	}
	if r.provider.Spec.Auth.Type != AuthAWSSigV4 {
		if len(r.Spec.AuthParams) > 0 {
			p.add("spec.authParams", "only allowed with auth type %s", AuthAWSSigV4)
		}
		return
	}
	for _, k := range []string{"service", "region"} {
		if _, ok := r.Spec.AuthParams[k]; !ok {
			p.add("spec.authParams."+k, "required by auth type %s", AuthAWSSigV4)
		}
	}
}

// checkSecretRefs rejects the fields the schema already declares, because kbridge adds them itself.
func (r *Resource) checkSecretRefs(p *problems) {
	for i, name := range r.Spec.SecretRefs {
		at := fmt.Sprintf("spec.secretRefs[%d]", i)
		if !identifierRe.MatchString(name) {
			p.add(at, "must be an identifier")
		}
		if _, ok := r.Spec.CRD.Schema.Properties[name]; ok {
			p.add(at, "%q is added by kbridge; remove it from the schema", name)
		}
		if slices.Index(r.Spec.SecretRefs, name) != i {
			p.add(at, "duplicate field %q", name)
		}
	}
}

// checkSecretUse keeps secret values out of the status, the URLs and the requests to other endpoints.
func (r *Resource) checkSecretUse(p *problems) {
	check := func(path string, e *Expr) {
		if e != nil && e.uses("secrets") {
			p.add(path, "secrets is only available in create and update steps")
		}
	}
	checkMap := func(path string, m map[string]*Expr) {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			check(path+"."+k, m[k])
		}
	}
	s := r.Spec
	checkMap("spec.params", s.Params)
	checkMap("spec.headers", s.Headers)
	checkMap("spec.authParams", s.AuthParams)
	check("spec.operations.read.observe", s.Operations.Read.Observe)
	check("spec.operations.create.id", s.Operations.Create.ID)
	if d := s.Discovery; d != nil {
		checkMap("spec.discovery", map[string]*Expr{"items": d.Items, "id": d.ID, "forProvider": d.ForProvider, "name": d.Name})
		lists := map[string][]Step{"spec.discovery.steps": d.Steps}
		if d.Scope != nil {
			check("spec.discovery.scope.items", d.Scope.Items)
			lists["spec.discovery.scope.steps"] = d.Scope.Steps
		}
		for path, steps := range lists {
			for i, st := range steps {
				at := fmt.Sprintf("%s[%d]", path, i)
				check(at+".when", st.When)
				check(at+".body", st.Body)
				checkMap(at+".headers", st.Headers)
			}
		}
	}
	for _, op := range r.stepLists() {
		for i, st := range op.steps {
			at := fmt.Sprintf("spec.operations.%s.steps[%d]", op.name, i)
			// A poll is another request, built from the wait expressions.
			if w := st.Wait; w != nil {
				checkMap(at+".wait.params", w.Params)
				checkMap(at+".wait", map[string]*Expr{"when": w.When, "done": w.Done, "failed": w.Failed, "message": w.Message})
			}
			if op.name == "create" || op.name == "update" {
				continue
			}
			check(at+".when", st.When)
			check(at+".body", st.Body)
			checkMap(at+".headers", st.Headers)
		}
	}
}
