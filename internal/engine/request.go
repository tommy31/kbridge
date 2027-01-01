package engine

import (
	"bytes"
	"context"
	"crypto/md5" // #nosec G501 -- Content-MD5 is a protocol checksum, not a security control.
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"

	"kbridge/internal/descriptor"
)

// dnsLabelRe keeps a spec value from adding a port, a path or another domain to the target host.
var dnsLabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// mediaTypes maps each encoding to its Content-Type and Accept value.
var mediaTypes = map[descriptor.Encoding]string{
	descriptor.EncodingJSON: "application/json",
	descriptor.EncodingXML:  "application/xml",
}

// FormMediaType is the Content-Type of a step that sends its body as form fields.
const FormMediaType = "application/x-www-form-urlencoded"

// build renders a step into an authenticated request.
func build(ctx context.Context, c Call, s *descriptor.Step, vars descriptor.Vars) (*http.Request, error) {
	r := c.Resource
	p := r.Provider()
	target, err := renderURL(ctx, c, s, vars)
	if err != nil {
		return nil, err
	}
	body, err := encodeBody(ctx, p.Spec.Encoding, s, vars)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, s.Method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	setContentHeaders(req, p, body)
	if s.Form && len(body) > 0 {
		req.Header.Set("Content-Type", FormMediaType)
	}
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
func renderURL(ctx context.Context, c Call, s *descriptor.Step, vars descriptor.Vars) (string, error) {
	r := c.Resource
	param := func(name string) (string, error) {
		if name == "id" {
			return vars.ID, nil
		}
		if v, ok := c.pathValues[name]; ok {
			return v, nil
		}
		v, err := r.Spec.Params[name].EvalString(ctx, vars)
		if err != nil {
			return "", fmt.Errorf("param %s: %w", name, err)
		}
		return v, nil
	}
	base, err := baseURL(c, param)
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
	if u.Scheme != "https" || !hostAllowed(c, u.Host) {
		return "", fmt.Errorf("host %q is not allowed", u.Host)
	}
	return u.String(), nil
}

// baseURL returns the address of the API, which a self-hosted provider takes from its ProviderConfig.
func baseURL(c Call, param func(name string) (string, error)) (string, error) {
	if c.Resource.Provider().Spec.SelfHosted {
		return c.Endpoint, nil
	}
	endpoint := c.Resource.Endpoint()
	if c.endpoint != nil {
		endpoint = c.endpoint
	}
	return endpoint.Render(func(name string) (string, error) {
		v, err := param(name)
		if err == nil && !dnsLabelRe.MatchString(v) {
			err = fmt.Errorf("endpoint param %s: %q is not a lowercase DNS label", name, v)
		}
		return v, err
	})
}

// hostAllowed keeps the requests of a self-hosted provider on the host of its ProviderConfig endpoint.
func hostAllowed(c Call, host string) bool {
	p := c.Resource.Provider()
	if !p.Spec.SelfHosted {
		return p.HostAllowed(host)
	}
	base, err := url.Parse(c.Endpoint)
	return err == nil && base.Host != "" && base.Host == host
}

// encodeBody evaluates the body expression and encodes it; a null body sends no payload.
func encodeBody(ctx context.Context, enc descriptor.Encoding, s *descriptor.Step, vars descriptor.Vars) ([]byte, error) {
	if s.Body == nil {
		return nil, nil
	}
	v, err := s.Body.Eval(ctx, vars)
	if err != nil {
		return nil, fmt.Errorf("body: %w", err)
	}
	if v == nil {
		return nil, nil
	}
	if s.Form {
		return encodeForm(v)
	}
	return Encode(enc, v)
}

// encodeForm writes a map as form fields: a text goes as it is, any other value as JSON.
func encodeForm(v any) ([]byte, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("body: a form body must be a map of fields")
	}
	form := url.Values{}
	for name, val := range m {
		text, ok := val.(string)
		if !ok {
			raw, err := json.Marshal(val)
			if err != nil {
				return nil, fmt.Errorf("body: form field %s: %w", name, err)
			}
			text = string(raw)
		}
		form.Set(name, text)
	}
	return []byte(form.Encode()), nil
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

// setHeaders lets later sets override earlier ones, and an empty value drop a header that does not apply.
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
