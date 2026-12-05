package descriptor

import (
	"fmt"
	"strings"
)

// Template is a URL or path pattern with {name} placeholders.
type Template struct {
	parts []part
}

// part is either a literal chunk or a placeholder name.
type part struct {
	literal string
	param   string
}

// ParseTemplate splits s into literal chunks and {name} placeholders.
func ParseTemplate(s string) (*Template, error) {
	t := &Template{}
	for rest := s; rest != ""; {
		open, end := strings.IndexByte(rest, '{'), strings.IndexByte(rest, '}')
		if open < 0 && end < 0 {
			t.parts = append(t.parts, part{literal: rest})
			break
		}
		if open < 0 || end < open {
			return nil, fmt.Errorf("unbalanced braces in %q", s)
		}
		if open > 0 {
			t.parts = append(t.parts, part{literal: rest[:open]})
		}
		name := rest[open+1 : end]
		if !identifierRe.MatchString(name) {
			return nil, fmt.Errorf("invalid placeholder %q in %q", name, s)
		}
		t.parts = append(t.parts, part{param: name})
		rest = rest[end+1:]
	}
	return t, nil
}

// Params returns the placeholder names in order of appearance.
func (t *Template) Params() []string {
	var names []string
	for _, p := range t.parts {
		if p.param != "" {
			names = append(names, p.param)
		}
	}
	return names
}

// Render replaces each placeholder with the value returned by resolve.
// The caller escapes values, because host and path segments need different rules.
func (t *Template) Render(resolve func(name string) (string, error)) (string, error) {
	var b strings.Builder
	for _, p := range t.parts {
		if p.param == "" {
			b.WriteString(p.literal)
			continue
		}
		v, err := resolve(p.param)
		if err != nil {
			return "", err
		}
		b.WriteString(v)
	}
	return b.String(), nil
}
