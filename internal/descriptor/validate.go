package descriptor

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"cel.dev/cel-go/cel"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	defaultDriftInterval = 10 * time.Minute
	minDriftInterval     = 30 * time.Second
	maxTimeout           = 5 * time.Minute
	// maxWait bounds the time one step can hold a worker.
	maxWait = 30 * time.Minute
)

var (
	identifierRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*$`)
	versionRe    = regexp.MustCompile(`^v[1-9][0-9]*((alpha|beta)[1-9][0-9]*)?$`)
	kindRe       = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
	headerNameRe = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
	methods      = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}
	// reservedHeaders are set by the engine: overriding them would break authentication or routing.
	reservedHeaders = []string{"authorization", "host", "content-length"}
)

// problems collects validation errors, each prefixed with the field path it concerns.
type problems []error

// add records a problem at path.
func (p *problems) add(path, format string, args ...any) {
	*p = append(*p, fmt.Errorf("%s: %s", path, fmt.Sprintf(format, args...)))
}

// validate checks the provider spec and compiles its host patterns and expressions.
func (pv *Provider) validate(env *cel.Env) problems {
	var p problems
	p.header(pv.Header)
	s := &pv.Spec
	p.address(s)
	if s.Encoding != EncodingJSON && s.Encoding != EncodingXML {
		p.add("spec.encoding", "must be %s or %s", EncodingJSON, EncodingXML)
	}
	p.auth("spec.auth", s.Auth)
	if s.RateLimit.RPS <= 0 || s.RateLimit.Burst < 1 {
		p.add("spec.rateLimit", "rps must be > 0 and burst >= 1")
	}
	if d := s.Timeout.Duration; d <= 0 || d > maxTimeout {
		p.add("spec.timeout", "must be > 0 and <= %s", maxTimeout)
	}
	p.statuses("spec.retryable", s.Retryable)
	p.expr(env, "spec.errorMessage", s.ErrorMessage, cel.StringType)
	return p
}

// address checks where the provider takes the address of its API from.
func (p *problems) address(s *ProviderSpec) {
	if s.SelfHosted {
		if s.Endpoint != "" || len(s.AllowedHosts) > 0 {
			p.add("spec.selfHosted", "excludes endpoint and allowedHosts, which the ProviderConfig replaces")
		}
		return
	}
	if s.Endpoint != "" {
		s.endpoint = p.endpoint("spec.endpoint", s.Endpoint)
	}
	s.allowedHosts = p.hosts("spec.allowedHosts", s.AllowedHosts)
}

// validate checks the resource against its provider and compiles every expression.
func (r *Resource) validate(env *cel.Env, providers map[string]*Provider) problems {
	var p problems
	p.header(r.Header)
	s := &r.Spec
	r.provider = providers[s.Provider]
	if r.provider == nil {
		p.add("spec.provider", "unknown provider %q", s.Provider)
	}
	p.crd("spec.crd", s.CRD)
	r.endpoint = r.resolveEndpoint(&p)
	for _, k := range slices.Sorted(maps.Keys(s.Params)) {
		if !identifierRe.MatchString(k) || k == "id" {
			p.add("spec.params."+k, "must be an identifier other than id")
		}
	}
	p.exprMap(env, "spec.params", s.Params, cel.StringType)
	p.headers(env, "spec.headers", s.Headers)
	r.checkAuthParams(env, &p)
	p.drift("spec.drift", &s.Drift)
	r.checkSecretRefs(&p)
	p.operations(env, "spec.operations", &s.Operations, append(mutableFields(s.CRD), s.SecretRefs...))
	r.validateDiscovery(env, &p)
	r.checkPlaceholders(&p)
	r.checkSecretUse(&p)
	return p
}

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

// header checks the apiVersion and name shared by every document.
func (p *problems) header(h Header) {
	if h.APIVersion != APIVersion {
		p.add("apiVersion", "must be %s", APIVersion)
	}
	if errs := validation.IsDNS1123Label(h.Metadata.Name); len(errs) > 0 {
		p.add("metadata.name", "%s", strings.Join(errs, "; "))
	}
}

// endpoint parses an https base URL template.
func (p *problems) endpoint(path, raw string) *Template {
	switch {
	case !strings.HasPrefix(raw, "https://"):
		p.add(path, "must start with https://")
	case strings.ContainsAny(raw, "?#"):
		p.add(path, "must not contain a query or fragment")
	case strings.HasSuffix(raw, "/"):
		p.add(path, "must not end with /")
	default:
		t, err := ParseTemplate(raw)
		if err != nil {
			p.add(path, "%v", err)
		}
		return t
	}
	return nil
}

// hosts anchors each allowed host pattern as a whole, so that an alternation such as ^a|b$ cannot match a partial host.
func (p *problems) hosts(path string, patterns []string) []*regexp.Regexp {
	if len(patterns) == 0 {
		p.add(path, "at least one pattern is required")
		return nil
	}
	out := make([]*regexp.Regexp, 0, len(patterns))
	for i, raw := range patterns {
		at := fmt.Sprintf("%s[%d]", path, i)
		if len(raw) < 2 || !strings.HasPrefix(raw, "^") || !strings.HasSuffix(raw, "$") {
			p.add(at, "must be anchored with ^ and $")
			continue
		}
		re, err := regexp.Compile("^(?:" + raw[1:len(raw)-1] + ")$")
		if err != nil {
			p.add(at, "%v", err)
			continue
		}
		out = append(out, re)
	}
	return out
}

// auth checks the authentication scheme and its scheme-specific fields.
func (p *problems) auth(path string, a Auth) {
	switch a.Type {
	case AuthHeader:
		if !headerNameRe.MatchString(a.Header) {
			p.add(path+".header", "must be a valid HTTP header name")
		}
		return
	case AuthBearer, AuthBasic, AuthAWSSigV4:
	default:
		p.add(path+".type", "must be one of %s, %s, %s, %s", AuthBearer, AuthHeader, AuthBasic, AuthAWSSigV4)
		return
	}
	if a.Header != "" {
		p.add(path+".header", "only allowed with type %s", AuthHeader)
	}
}

// statuses checks that every code is a valid HTTP status.
func (p *problems) statuses(path string, codes []int) {
	for i, c := range codes {
		p.status(fmt.Sprintf("%s[%d]", path, i), c)
	}
}

// status checks that code is a valid HTTP status.
func (p *problems) status(path string, code int) {
	if code < 100 || code > 599 {
		p.add(path, "invalid HTTP status %d", code)
	}
}

// method checks that m is a supported HTTP method.
func (p *problems) method(path, m string) {
	if !slices.Contains(methods, m) {
		p.add(path, "must be one of %s", strings.Join(methods, ", "))
	}
}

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
