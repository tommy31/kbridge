// Package engine runs descriptor operations as authenticated HTTP calls.
package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"

	"kbridge/internal/descriptor"
	"kbridge/internal/outbound"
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
	// AllowHTTP accepts an endpoint without TLS, as the ProviderConfig of a self-hosted provider may ask.
	AllowHTTP bool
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

// sender sends one request for the engine; *outbound.Sender implements it.
type sender interface {
	Send(ctx context.Context, r outbound.Request) (outbound.Reply, error)
}

// Engine executes descriptor operations. It is safe for concurrent use when its sender is.
type Engine struct {
	sender sender
}

// New returns an engine that sends its requests through s.
func New(s sender) *Engine {
	return &Engine{sender: s}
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
	cause := unwrittenCause(err)
	if cause == nil {
		return false
	}
	if _, unsent := cause.(*unsentError); unsent { //nolint:errorlint // only the failure of the step itself counts.
		return true
	}
	refusal, direct := responseError(cause)
	return direct && !refusal.Retryable
}

// RetryableRefused reports an operation that changed nothing and that the provider asks to retry: before any step
// wrote, the provider answered a client error listed in its retryable statuses. The caller retries the operation
// and must not treat it as done.
func RetryableRefused(err error) bool {
	refusal, direct := responseError(unwrittenCause(err))
	return direct && refusal.Retryable
}

// unwrittenCause returns the cause of the failure of a step when no earlier step of the operation wrote, or nil
// otherwise.
func unwrittenCause(err error) error {
	var step *stepError
	if !errors.As(err, &step) || step.wrote {
		return nil
	}
	return step.err
}

// responseError returns the response of the step itself when it is a client error, not one that its wait polled
// afterwards, which comes after a request the provider accepted.
func responseError(cause error) (*APIError, bool) {
	refusal, direct := cause.(*APIError) //nolint:errorlint // a wrapped APIError comes from the wait, after the request was accepted.
	return refusal, direct && refusal.Status >= 400 && refusal.Status < 500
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

// send sends one request and classifies the response. The build runs under the provider timeout, and a build
// failure is marked as unsent, so that Refused can tell that nothing left.
func (e *Engine) send(ctx context.Context, c Call, s *descriptor.Step, vars descriptor.Vars) (map[string]any, error) {
	p := c.Resource.Provider()
	reply, err := e.sender.Send(ctx, outbound.Request{
		Build: func(ctx context.Context) (*http.Request, error) {
			req, err := build(ctx, c, s, vars)
			if err != nil {
				return nil, &unsentError{err: err}
			}
			return req, nil
		},
		Key:      c.LimiterKey,
		Provider: p.Metadata.Name,
		Limit:    outbound.Limit{RPS: p.Spec.RateLimit.RPS, Burst: p.Spec.RateLimit.Burst},
		Timeout:  p.Spec.Timeout.Duration,
		Insecure: c.InsecureTLS,
	})
	if err != nil {
		return nil, err
	}
	return classify(ctx, p, s, reply)
}
