// Package engine runs descriptor operations as authenticated HTTP calls.
package engine

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/time/rate"

	"kbridge/internal/descriptor"
)

// errAbsent signals a read step answered with an absentOn status.
var errAbsent = errors.New("external object is absent")

// Credentials holds the secret material of one ProviderConfig.
type Credentials struct {
	// Values holds secret keys such as token, value, username and password.
	Values map[string]string
	// AWS provides the keys that sign requests for the awsSigV4 scheme.
	AWS aws.CredentialsProvider
}

// Call carries what one operation needs: the resource, its credentials and the expression variables.
type Call struct {
	Resource    *descriptor.Resource
	Credentials Credentials
	// Endpoint is the base URL that a self-hosted provider takes from its ProviderConfig.
	Endpoint string
	// InsecureTLS accepts any certificate, as the ProviderConfig of a self-hosted provider may ask.
	InsecureTLS bool
	// LimiterKey identifies the credentials that share one rate limit, usually the ProviderConfig name.
	LimiterKey string
	Vars       descriptor.Vars
	// pathValues fills the placeholders that a wait takes from the response of its step.
	pathValues map[string]string
	// endpoint replaces the resource endpoint, for the listing calls of a discovery.
	endpoint *descriptor.Template
}

// Observation is the outcome of a read operation.
type Observation struct {
	Exists bool
	State  map[string]any
}

// Engine executes descriptor operations. It is safe for concurrent use.
type Engine struct {
	client *http.Client
	// insecure serves the calls that accept any certificate.
	insecure *http.Client
	metrics  *metrics
	mu       sync.Mutex
	limiters map[string]*rate.Limiter
}

// New returns an engine that sends through transport, and through insecure the calls that accept any certificate.
func New(transport, insecure http.RoundTripper) *Engine {
	return &Engine{
		client:   newClient(transport),
		insecure: newClient(insecure),
		metrics:  newMetrics(),
		limiters: map[string]*rate.Limiter{},
	}
}

// newClient never follows redirects, which would bypass the allowed host check and break signatures.
func newClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// DefaultTransport returns an HTTP transport that requires TLS 1.2 or later.
func DefaultTransport() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	return t
}

// InsecureTransport returns an HTTP transport that accepts any certificate, for self-hosted APIs with a self-signed one.
func InsecureTransport() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true} // #nosec G402 -- opt-in of a ProviderConfig.
	return t
}

// Collectors returns the Prometheus collectors of the engine, for the caller to register.
func (e *Engine) Collectors() []prometheus.Collector {
	return e.metrics.collectors()
}

// Read runs the read operation; an absentOn status or a null projection means the external object does not exist.
func (e *Engine) Read(ctx context.Context, c Call) (Observation, error) {
	ops := c.Resource.Spec.Operations
	steps, err := e.run(ctx, c, "read", ops.Read.Steps)
	if errors.Is(err, errAbsent) {
		return Observation{}, nil
	}
	if err != nil {
		return Observation{}, err
	}
	vars := c.Vars
	vars.Steps = steps
	v, err := ops.Read.Observe.Eval(ctx, vars)
	if err != nil {
		return Observation{}, fmt.Errorf("read observe: %w", err)
	}
	if v == nil {
		return Observation{}, nil
	}
	state, ok := v.(map[string]any)
	if !ok {
		return Observation{}, fmt.Errorf("read observe: got %T, want a map or null", v)
	}
	return Observation{Exists: true, State: state}, nil
}

// Create runs the create operation and returns the external name of the new object.
func (e *Engine) Create(ctx context.Context, c Call) (string, error) {
	steps, err := e.run(ctx, c, "create", c.Resource.Spec.Operations.Create.Steps)
	if err != nil {
		return "", err
	}
	c.Vars.Steps = steps
	return ExternalName(ctx, c)
}

// ExternalName succeeds without step results when the name derives from the spec, which recovers it after a crash.
func ExternalName(ctx context.Context, c Call) (string, error) {
	id, err := c.Resource.Spec.Operations.Create.ID.EvalString(ctx, c.Vars)
	if err != nil {
		return "", fmt.Errorf("create id: %w", err)
	}
	if id == "" {
		return "", errors.New("create id: empty external name")
	}
	return id, nil
}

// Update runs the update operation. c.Vars.Changed lists the fields to converge.
func (e *Engine) Update(ctx context.Context, c Call) error {
	update := c.Resource.Spec.Operations.Update
	if update == nil {
		return errors.New("resource has no update operation")
	}
	_, err := e.run(ctx, c, "update", update.Steps)
	return err
}

// Delete runs the delete operation.
func (e *Engine) Delete(ctx context.Context, c Call) error {
	_, err := e.run(ctx, c, "delete", c.Resource.Spec.Operations.Delete.Steps)
	return err
}

// run executes steps in order and returns the results of the named ones.
func (e *Engine) run(ctx context.Context, c Call, op string, steps []descriptor.Step) (map[string]any, error) {
	results := map[string]any{}
	wrote := false
	for i := range steps {
		s := &steps[i]
		vars := c.Vars
		vars.Steps = results
		res, err := e.step(ctx, c, s, vars)
		if err != nil {
			return nil, &stepError{op: op, label: label(i, s), wrote: wrote, err: err}
		}
		// A step that its condition skipped returns nothing and sent nothing.
		wrote = wrote || (res != nil && s.Method != http.MethodGet)
		if res != nil && s.Name != "" {
			results[s.Name] = res
		}
	}
	return results, nil
}

// stepError locates the step that failed, so that a caller can tell a request refused before any change from a
// later failure.
type stepError struct {
	op    string
	label string
	// wrote reports that an earlier step of the operation sent a request that the provider accepted and that was
	// not a read.
	wrote bool
	err   error
}

// unsentError marks a step that failed before its request left, so that it changed nothing.
type unsentError struct{ err error }

// Error returns the cause as it is.
func (e *unsentError) Error() string { return e.err.Error() }

// Unwrap lets errors.As reach the cause.
func (e *unsentError) Unwrap() error { return e.err }

// Error names the operation and the step before the cause.
func (e *stepError) Error() string { return fmt.Sprintf("%s step %s: %v", e.op, e.label, e.err) }

// Unwrap lets errors.As reach the cause.
func (e *stepError) Unwrap() error { return e.err }

// Refused reports an operation that changed nothing: before any step wrote, the provider answered a request with
// a client error that it does not ask to retry, or a request could not be built. Reads that came first, such as
// the lookup of an identifier by its name, change nothing. A failure after a write, or of the wait of a step, comes
// after a request the provider accepted, and a server error does not tell what it did.
func Refused(err error) bool {
	var step *stepError
	if !errors.As(err, &step) || step.wrote {
		return false
	}
	if _, unsent := step.err.(*unsentError); unsent { //nolint:errorlint // only the failure of the step itself counts.
		return true
	}
	// The response of the step itself, not one that its wait polled afterwards.
	refusal, direct := step.err.(*APIError) //nolint:errorlint // a wrapped APIError comes from the wait, after the request was accepted.
	return direct && !refusal.Retryable && refusal.Status >= 400 && refusal.Status < 500
}

// label names a step in error messages.
func label(i int, s *descriptor.Step) string {
	if s.Name != "" {
		return s.Name
	}
	return strconv.Itoa(i)
}

// step runs one step and waits for the work it started; a skipped step returns a nil result.
func (e *Engine) step(ctx context.Context, c Call, s *descriptor.Step, vars descriptor.Vars) (map[string]any, error) {
	if s.When != nil {
		ok, err := s.When.EvalBool(ctx, vars)
		if err != nil || !ok {
			return nil, err
		}
	}
	res, err := e.send(ctx, c, s, vars)
	if err != nil || s.Wait == nil {
		return res, err
	}
	vars.Response = res
	if err := e.wait(ctx, c, s.Wait, vars); err != nil {
		return nil, fmt.Errorf("wait: %w", err)
	}
	return res, nil
}

// send sends one request and classifies the response.
func (e *Engine) send(ctx context.Context, c Call, s *descriptor.Step, vars descriptor.Vars) (map[string]any, error) {
	p := c.Resource.Provider()
	if err := e.limiter(c.LimiterKey, p.Spec.RateLimit).Wait(ctx); err != nil {
		return nil, fmt.Errorf("rate limit: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, p.Spec.Timeout.Duration)
	defer cancel()
	req, err := build(ctx, c, s, vars)
	if err != nil {
		return nil, &unsentError{err: err}
	}
	client := e.client
	if c.InsecureTLS {
		client = e.insecure
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		e.metrics.observe(p.Metadata.Name, s.Method, "error", time.Since(start))
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := readLimited(resp.Body)
	e.metrics.observe(p.Metadata.Name, s.Method, strconv.Itoa(resp.StatusCode), time.Since(start))
	logr.FromContextOrDiscard(ctx).V(1).Info("api call", "provider", p.Metadata.Name,
		"method", req.Method, "host", req.URL.Host, "path", req.URL.Path, "status", resp.StatusCode)
	if err != nil {
		return nil, err
	}
	return classify(ctx, p, s, reply{status: resp.StatusCode, header: resp.Header, body: raw})
}

// limiter returns the rate limiter shared by one set of credentials, rebuilt when the provider limits change.
func (e *Engine) limiter(key string, rl descriptor.RateLimit) *rate.Limiter {
	e.mu.Lock()
	defer e.mu.Unlock()
	l, ok := e.limiters[key]
	if !ok || l.Limit() != rate.Limit(rl.RPS) || l.Burst() != rl.Burst {
		l = rate.NewLimiter(rate.Limit(rl.RPS), rl.Burst)
		e.limiters[key] = l
	}
	return l
}
