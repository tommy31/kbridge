package descriptor

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	defaultDriftInterval = 10 * time.Minute
	minDriftInterval     = 30 * time.Second
)

var (
	versionRe = regexp.MustCompile(`^v[1-9][0-9]*((alpha|beta)[1-9][0-9]*)?$`)
	kindRe    = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
)

// crd checks the settings of the generated custom resource definition.
func (p *problems) crd(path string, c CRD) {
	if errs := validation.IsDNS1123Subdomain(c.Group); len(errs) > 0 || !strings.Contains(c.Group, ".") {
		p.add(path+".group", "must be a DNS subdomain containing a dot")
	}
	if !versionRe.MatchString(c.Version) {
		p.add(path+".version", "must look like v1, v1beta1 or v1alpha1")
	}
	if !kindRe.MatchString(c.Kind) {
		p.add(path+".kind", "must be UpperCamelCase")
	}
	if c.Schema.Type != "object" || len(c.Schema.Properties) == 0 {
		p.add(path+".schema", "must be an object with properties")
	}
	for i, name := range c.Immutable {
		at := fmt.Sprintf("%s.immutable[%d]", path, i)
		if _, ok := c.Schema.Properties[name]; !ok {
			p.add(at, "unknown property %q", name)
		}
		// The generated CRD references immutable fields in CEL validation rules.
		if !identifierRe.MatchString(name) {
			p.add(at, "must be an identifier")
		}
		if slices.Index(c.Immutable, name) != i {
			p.add(at, "duplicate property %q", name)
		}
	}
}

// resolveEndpoint returns the resource endpoint, or the provider one when the resource has none.
func (r *Resource) resolveEndpoint(p *problems) *Template {
	switch {
	case r.provider != nil && r.provider.Spec.SelfHosted:
		if r.Spec.Endpoint != "" {
			p.add("spec.endpoint", "not allowed: the ProviderConfig gives the address of provider %q", r.Spec.Provider)
		}
		return nil
	case r.Spec.Endpoint != "":
		return p.endpoint("spec.endpoint", r.Spec.Endpoint)
	case r.provider == nil:
		return nil
	case r.provider.Spec.Endpoint == "":
		p.add("spec.endpoint", "required because provider %q has no endpoint", r.Spec.Provider)
	}
	return r.provider.Spec.endpoint
}

// drift applies the drift defaults and checks the result.
func (p *problems) drift(path string, d *Drift) {
	if d.Interval.Duration == 0 {
		d.Interval.Duration = defaultDriftInterval
	}
	if d.Policy == "" {
		d.Policy = DriftReapply
	}
	if d.Interval.Duration < minDriftInterval {
		p.add(path+".interval", "must be at least %s", minDriftInterval)
	}
	switch d.Policy {
	case DriftReapply, DriftAlert, DriftIgnore:
	default:
		p.add(path+".policy", "must be %s, %s or %s", DriftReapply, DriftAlert, DriftIgnore)
	}
}

// checkPlaceholders verifies that every template placeholder has a value source.
func (r *Resource) checkPlaceholders(p *problems) {
	if r.endpoint != nil {
		for _, name := range r.endpoint.Params() {
			if _, ok := r.Spec.Params[name]; !ok {
				p.add("spec.endpoint", "placeholder {%s} must be a param", name)
			}
		}
	}
	if d := r.Spec.Discovery; d != nil {
		if d.endpoint != nil {
			// The scope steps use the endpoint too, and they have no spec.
			r.checkDiscoveryPath(p, "spec.discovery.endpoint", d.endpoint, d.Scope != nil && len(d.Scope.Steps) == 0)
		}
		if d.Scope != nil {
			for i, s := range d.Scope.Steps {
				if s.path != nil {
					r.checkDiscoveryPath(p, fmt.Sprintf("spec.discovery.scope.steps[%d].path", i), s.path, false)
				}
			}
		}
		for i, s := range d.Steps {
			if s.path != nil {
				r.checkDiscoveryPath(p, fmt.Sprintf("spec.discovery.steps[%d].path", i), s.path, d.Scope != nil)
			}
		}
	}
	for _, op := range r.stepLists() {
		for i, s := range op.steps {
			if s.path == nil {
				continue
			}
			at := fmt.Sprintf("spec.operations.%s.steps[%d].path", op.name, i)
			r.checkPath(p, at, s.path, op.name == "create", nil)
			r.checkWaitPath(p, fmt.Sprintf("spec.operations.%s.steps[%d].wait", op.name, i), s.Wait, op.name == "create")
		}
	}
}

// checkPath verifies the placeholders of one path; extra holds the values a wait adds to the resource params.
func (r *Resource) checkPath(p *problems, at string, t *Template, create bool, extra map[string]*Expr) {
	for _, name := range t.Params() {
		_, isParam := r.Spec.Params[name]
		_, isExtra := extra[name]
		switch {
		// The external name does not exist before the create operation has run.
		case name == "id" && create:
			p.add(at, "{id} is not available during create")
		case name != "id" && !isParam && !isExtra:
			p.add(at, "unknown placeholder {%s}", name)
		}
	}
}

// checkWaitPath verifies the poll path of a wait, whose own params must not hide those of the resource.
func (r *Resource) checkWaitPath(p *problems, at string, w *Wait, create bool) {
	if w == nil {
		return
	}
	for _, k := range slices.Sorted(maps.Keys(w.Params)) {
		if _, ok := r.Spec.Params[k]; ok {
			p.add(at+".params."+k, "already a param of the resource")
		}
	}
	if w.poll.path != nil {
		r.checkPath(p, at+".path", w.poll.path, create, w.Params)
	}
}

// mutableFields lists the schema properties not declared immutable, sorted.
func mutableFields(c CRD) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(c.Schema.Properties)) {
		if !slices.Contains(c.Immutable, name) {
			out = append(out, name)
		}
	}
	return out
}
