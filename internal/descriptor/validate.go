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
	maxTimeout = 5 * time.Minute
)

var (
	identifierRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*$`)
	headerNameRe = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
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
