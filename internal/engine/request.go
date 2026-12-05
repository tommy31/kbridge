package engine

import (
	"bytes"
	"context"
	"crypto/md5" // #nosec G501 -- Content-MD5 is a protocol checksum, not a security control.
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"

	"kbridge/internal/descriptor"
)

// dnsLabelRe restricts endpoint params to one lowercase DNS label, so that a spec value
// cannot add a port, a path or another domain to the target host.
var dnsLabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// mediaTypes maps each encoding to its Content-Type and Accept value.
var mediaTypes = map[descriptor.Encoding]string{
	descriptor.EncodingJSON: "application/json",
	descriptor.EncodingXML:  "application/xml",
}

// build renders a step into an authenticated request.
func build(ctx context.Context, c Call, s *descriptor.Step, vars descriptor.Vars) (*http.Request, error) {
	r := c.Resource
	p := r.Provider()
	target, err := renderURL(ctx, r, s, vars)
	if err != nil {
		return nil, err
	}
	body, err := encodeBody(ctx, p.Spec.Encoding, s.Body, vars)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, s.Method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	setContentHeaders(req, p, body)
	if err := setHeaders(ctx, req, vars, r.Spec.Headers, s.Headers); err != nil {
		return nil, err
	}
	params, err := evalAll(ctx, r.Spec.AuthParams, vars)
	if err != nil {
		return nil, fmt.Errorf("auth params: %w", err)
	}
	if err := (signing{auth: p.Spec.Auth, creds: c.Credentials, params: params}).apply(ctx, req, body); err != nil {
		return nil, err
	}
	return req, nil
}

// renderURL renders the endpoint and the step path, then checks the host against the provider allowlist.
func renderURL(ctx context.Context, r *descriptor.Resource, s *descriptor.Step, vars descriptor.Vars) (string, error) {
	param := func(name string) (string, error) {
		if name == "id" {
			return vars.ID, nil
		}
		v, err := r.Spec.Params[name].EvalString(ctx, vars)
		if err != nil {
			return "", fmt.Errorf("param %s: %w", name, err)
		}
		return v, nil
	}
	base, err := r.Endpoint().Render(func(name string) (string, error) {
		v, err := param(name)
		if err == nil && !dnsLabelRe.MatchString(v) {
			err = fmt.Errorf("endpoint param %s: %q is not a lowercase DNS label", name, v)
		}
		return v, err
	})
	if err != nil {
		return "", err
	}
	path, err := s.PathTemplate().Render(func(name string) (string, error) {
		v, err := param(name)
		if err == nil && (v == "" || v == "." || v == "..") {
			err = fmt.Errorf("path param %s: %q is not a valid path segment", name, v)
		}
		return url.PathEscape(v), err
	})
	if err != nil {
		return "", err
	}
	u, err := url.Parse(base + path)
	if err != nil {
		return "", err
	}
	if u.Scheme != "https" || !r.Provider().HostAllowed(u.Host) {
		return "", fmt.Errorf("host %q is not allowed", u.Host)
	}
	return u.String(), nil
}

// encodeBody evaluates the body expression and encodes it; a null body sends no payload.
func encodeBody(ctx context.Context, enc descriptor.Encoding, e *descriptor.Expr, vars descriptor.Vars) ([]byte, error) {
	if e == nil {
		return nil, nil
	}
	v, err := e.Eval(ctx, vars)
	if err != nil {
		return nil, fmt.Errorf("body: %w", err)
	}
	if v == nil {
		return nil, nil
	}
	if enc == descriptor.EncodingXML {
		return encodeXML(v)
	}
	return json.Marshal(v)
}

// setContentHeaders declares the media type and, when the provider requires it, the body digest.
func setContentHeaders(req *http.Request, p *descriptor.Provider, body []byte) {
	req.Header.Set("Accept", mediaTypes[p.Spec.Encoding])
	if len(body) == 0 {
		return
	}
	req.Header.Set("Content-Type", mediaTypes[p.Spec.Encoding])
	if p.Spec.ContentMD5 {
		sum := md5.Sum(body) // #nosec G401 -- Content-MD5 is a protocol checksum, not a security control.
		req.Header.Set("Content-MD5", base64.StdEncoding.EncodeToString(sum[:]))
	}
}

// setHeaders evaluates header sets in order. Later sets override earlier ones and an empty
// value removes the header, which lets a descriptor send a header only when it applies.
func setHeaders(ctx context.Context, req *http.Request, vars descriptor.Vars, sets ...map[string]*descriptor.Expr) error {
	for _, set := range sets {
		for name, e := range set {
			v, err := e.EvalString(ctx, vars)
			if err != nil {
				return fmt.Errorf("header %s: %w", name, err)
			}
			if v == "" {
				req.Header.Del(name)
				continue
			}
			req.Header.Set(name, v)
		}
	}
	return nil
}

// evalAll evaluates a map of string expressions.
func evalAll(ctx context.Context, m map[string]*descriptor.Expr, vars descriptor.Vars) (map[string]string, error) {
	out := make(map[string]string, len(m))
	for k, e := range m {
		v, err := e.EvalString(ctx, vars)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", k, err)
		}
		out[k] = v
	}
	return out, nil
}
