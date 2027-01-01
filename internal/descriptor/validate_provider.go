package descriptor

import (
	"fmt"
	"regexp"
	"strings"
)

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
