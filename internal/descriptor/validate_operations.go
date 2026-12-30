package descriptor

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"cel.dev/cel-go/cel"
)

const (
	// maxWait bounds the time one step can hold a worker.
	maxWait = 30 * time.Minute
)

var (
	methods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}
	// reservedHeaders are set by the engine: overriding them would break authentication or routing.
	reservedHeaders = []string{"authorization", "host", "content-length"}
)

// method checks that m is a supported HTTP method.
func (p *problems) method(path, m string) {
	if !slices.Contains(methods, m) {
		p.add(path, "must be one of %s", strings.Join(methods, ", "))
	}
}

// operations checks every lifecycle operation; update is mandatory when a field is mutable.
func (p *problems) operations(env *cel.Env, path string, ops *Operations, mutable []string) {
	p.steps(env, path+".read.steps", ops.Read.Steps, true)
	p.requireExpr(env, path+".read.observe", ops.Read.Observe, cel.DynType)
	p.steps(env, path+".create.steps", ops.Create.Steps, false)
	p.requireExpr(env, path+".create.id", ops.Create.ID, cel.StringType)
	p.steps(env, path+".delete.steps", ops.Delete.Steps, false)
	switch {
	case ops.Update != nil:
		p.steps(env, path+".update.steps", ops.Update.Steps, false)
	case len(mutable) > 0:
		p.add(path+".update", "required because these fields are mutable: %s", strings.Join(mutable, ", "))
	}
}

// steps checks a step list and the uniqueness of step names.
func (p *problems) steps(env *cel.Env, path string, steps []Step, read bool) {
	if len(steps) == 0 {
		p.add(path, "at least one step is required")
		return
	}
	for i := range steps {
		s := &steps[i]
		at := fmt.Sprintf("%s[%d]", path, i)
		if s.Name != "" && !identifierRe.MatchString(s.Name) {
			p.add(at+".name", "must be an identifier")
		}
		if s.Name != "" && slices.IndexFunc(steps, func(o Step) bool { return o.Name == s.Name }) != i {
			p.add(at+".name", "duplicate step name %q", s.Name)
		}
		p.step(env, at, s, read)
	}
}

// step checks one HTTP call and compiles its expressions. absentOn only makes sense when reading.
func (p *problems) step(env *cel.Env, path string, s *Step, read bool) {
	p.method(path+".method", s.Method)
	s.path = p.stepPath(path+".path", s.Path)
	if s.Body != nil && (s.Method == "GET" || s.Method == "HEAD") {
		p.add(path+".body", "not allowed with %s", s.Method)
	}
	if s.Form && s.Body == nil {
		p.add(path+".form", "needs a body")
	}
	if len(s.AbsentOn) > 0 && !read {
		p.add(path+".absentOn", "only allowed in read steps")
	}
	p.statuses(path+".accept", s.Accept)
	p.statuses(path+".absentOn", s.AbsentOn)
	p.expr(env, path+".when", s.When, cel.BoolType)
	p.expr(env, path+".body", s.Body, cel.DynType)
	p.headers(env, path+".headers", s.Headers)
	if s.Wait != nil && read {
		p.add(path+".wait", "not allowed in read steps")
	}
	p.wait(env, path+".wait", s.Wait)
}

// wait checks the polling of asynchronous work and compiles its expressions.
func (p *problems) wait(env *cel.Env, path string, w *Wait) {
	if w == nil {
		return
	}
	for _, k := range slices.Sorted(maps.Keys(w.Params)) {
		if !identifierRe.MatchString(k) || k == "id" {
			p.add(path+".params."+k, "must be an identifier other than id")
		}
	}
	p.exprMap(env, path+".params", w.Params, cel.StringType)
	w.poll = &Step{Method: "GET", Path: w.Path, path: p.stepPath(path+".path", w.Path)}
	p.expr(env, path+".when", w.When, cel.BoolType)
	p.requireExpr(env, path+".done", w.Done, cel.BoolType)
	p.expr(env, path+".failed", w.Failed, cel.BoolType)
	p.expr(env, path+".message", w.Message, cel.StringType)
	if w.Interval.Duration <= 0 {
		p.add(path+".interval", "must be > 0")
	}
	if d := w.Timeout.Duration; d < w.Interval.Duration || d > maxWait {
		p.add(path+".timeout", "must be at least the interval and <= %s", maxWait)
	}
}

// stepPath rejects placeholders in the query, because their values are escaped as path segments.
func (p *problems) stepPath(path, raw string) *Template {
	if !strings.HasPrefix(raw, "/") {
		p.add(path, "must start with /")
		return nil
	}
	if i := strings.IndexByte(raw, '?'); i >= 0 && strings.ContainsAny(raw[i:], "{}") {
		p.add(path, "placeholders are not allowed in the query")
		return nil
	}
	t, err := ParseTemplate(raw)
	if err != nil {
		p.add(path, "%v", err)
	}
	return t
}

// headers checks header names and compiles their value expressions.
func (p *problems) headers(env *cel.Env, path string, m map[string]*Expr) {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if !headerNameRe.MatchString(k) {
			p.add(path+"."+k, "must be a valid HTTP header name")
		}
		if slices.Contains(reservedHeaders, strings.ToLower(k)) {
			p.add(path+"."+k, "is reserved for the engine")
		}
	}
	p.exprMap(env, path, m, cel.StringType)
}

// namedSteps pairs an operation name with its steps.
type namedSteps struct {
	name  string
	steps []Step
}

// stepLists returns the steps of every operation in a fixed order.
func (r *Resource) stepLists() []namedSteps {
	ops := r.Spec.Operations
	lists := []namedSteps{{"read", ops.Read.Steps}, {"create", ops.Create.Steps}, {"delete", ops.Delete.Steps}}
	if ops.Update != nil {
		lists = append(lists, namedSteps{"update", ops.Update.Steps})
	}
	return lists
}
