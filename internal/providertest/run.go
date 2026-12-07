package providertest

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/credentials"

	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
)

// Fixed credentials of every case, so that a test can check how a scheme sends them.
const (
	Token     = "test-token"
	Username  = "test-user"
	Password  = "test-password"
	AccessKey = "AKIDTEST"
)

// Result is the outcome of one test case. Err is nil when the case passed.
type Result struct {
	Resource string
	Case     string
	Err      error
}

// Run runs the cases of every test in set whose "resource: case" name matches filter, or
// every case when filter is nil.
func Run(ctx context.Context, set *descriptor.Set, filter *regexp.Regexp) []Result {
	resources := map[string]*descriptor.Resource{}
	for _, r := range set.Resources {
		resources[r.Key()] = r
	}
	var out []Result
	for _, rt := range set.Tests {
		r := resources[rt.Spec.Resource]
		for i := range rt.Spec.Cases {
			c := &rt.Spec.Cases[i]
			if filter != nil && !filter.MatchString(rt.Spec.Resource+": "+c.Name) {
				continue
			}
			out = append(out, Result{Resource: r.Key(), Case: c.Name, Err: runCase(ctx, r, rt.Spec.Config, c)})
		}
	}
	return out
}

// runCase runs one case and checks the calls and the result.
func runCase(ctx context.Context, r *descriptor.Resource, config map[string]string, c *descriptor.TestCase) error {
	s := &script{encoding: r.Provider().Spec.Encoding, calls: c.Calls}
	call := engine.Call{Resource: r, Credentials: fakeCredentials(), LimiterKey: r.Key() + "/" + c.Name, Vars: vars(config, c)}
	got, err := operate(ctx, engine.New(s), call, c.Operation)
	problems := append(s.problems, s.missing()...)
	if len(problems) == 0 {
		problems = expectations(c.Want, got, err)
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n"))
	}
	return nil
}

// outcome is what an operation produced.
type outcome struct {
	id      string
	obs     engine.Observation
	changed []string
}

// operate runs the operation of a case with the real engine.
func operate(ctx context.Context, e *engine.Engine, call engine.Call, op descriptor.TestOperation) (outcome, error) {
	var out outcome
	var err error
	switch op {
	case descriptor.TestRead:
		out.obs, err = e.Read(ctx, call)
	case descriptor.TestCreate:
		out.id, err = e.Create(ctx, call)
	case descriptor.TestUpdate:
		err = e.Update(ctx, call)
	case descriptor.TestDelete:
		err = e.Delete(ctx, call)
	case descriptor.TestSync:
		out, err = syncOnce(ctx, e, call)
	}
	return out, err
}

// syncOnce reads the object, creates it when absent, then updates the mutable fields that
// differ and reads it back, as one controller sync does under the Reapply policy.
func syncOnce(ctx context.Context, e *engine.Engine, call engine.Call) (outcome, error) {
	var out outcome
	var err error
	r := call.Resource
	if call.Vars.ID != "" || !r.ReadNeedsID() {
		if out.obs, err = e.Read(ctx, call); err != nil {
			return out, err
		}
	}
	if !out.obs.Exists {
		if out.id, err = e.Create(ctx, call); err != nil {
			return out, err
		}
		call.Vars.ID = out.id
		if out.obs, err = readExisting(ctx, e, call); err != nil {
			return out, err
		}
	}
	changed := engine.ChangedFields(call.Vars.Spec, out.obs.State)
	if immutable := slices.DeleteFunc(slices.Clone(changed), func(f string) bool { return !slices.Contains(r.Spec.CRD.Immutable, f) }); len(immutable) > 0 {
		return out, fmt.Errorf("immutable fields differ: %s", strings.Join(immutable, ", "))
	}
	if out.changed = changed; len(changed) == 0 {
		return out, nil
	}
	call.Vars.Changed, call.Vars.Observed = changed, out.obs.State
	if err := e.Update(ctx, call); err != nil {
		return out, err
	}
	if out.obs, err = readExisting(ctx, e, call); err != nil {
		return out, err
	}
	if still := engine.ChangedFields(call.Vars.Spec, out.obs.State); len(still) > 0 {
		return out, fmt.Errorf("still different after the update: %s", strings.Join(still, ", "))
	}
	return out, nil
}

// readExisting reads an object that must exist.
func readExisting(ctx context.Context, e *engine.Engine, call engine.Call) (engine.Observation, error) {
	obs, err := e.Read(ctx, call)
	if err == nil && !obs.Exists {
		err = errors.New("the object is absent after the write")
	}
	return obs, err
}

// expectations compares the outcome of an operation with the expected result.
func expectations(want descriptor.TestWant, got outcome, err error) []string {
	if want.Error != "" {
		if err == nil || !strings.Contains(err.Error(), want.Error) {
			return []string{fmt.Sprintf("error %v, want one containing %q", err, want.Error)}
		}
		return nil
	}
	if err != nil {
		return []string{fmt.Sprintf("unexpected error: %v", err)}
	}
	var problems []string
	if want.ID != "" && got.id != want.ID {
		problems = append(problems, fmt.Sprintf("id %q, want %q", got.id, want.ID))
	}
	if want.Absent && got.obs.Exists {
		problems = append(problems, fmt.Sprintf("object exists with %s, want absent", show(got.obs.State)))
	}
	if want.Observed != nil && (!got.obs.Exists || !engine.Equal(want.Observed, got.obs.State)) {
		problems = append(problems, fmt.Sprintf("observed %s, want %s", show(got.obs.State), show(want.Observed)))
	}
	if want.Changed != nil && !slices.Equal(got.changed, want.Changed) {
		problems = append(problems, fmt.Sprintf("changed %v, want %v", got.changed, want.Changed))
	}
	return problems
}

// vars builds the expression variables of a case.
func vars(config map[string]string, c *descriptor.TestCase) descriptor.Vars {
	cfg := make(map[string]any, len(config))
	for k, v := range config {
		cfg[k] = v
	}
	secrets := make(map[string]any, len(c.Secrets))
	for k, v := range c.Secrets {
		secrets[k] = v
	}
	return descriptor.Vars{
		Spec: c.Spec, Config: cfg, ID: c.ID, Secrets: secrets, Changed: c.Changed, Observed: c.Observed,
		Meta: map[string]any{
			"name": "test", "namespace": "test", "uid": "00000000-0000-0000-0000-000000000000",
			"generation": int64(1), "labels": map[string]any{}, "annotations": map[string]any{},
		},
	}
}

// fakeCredentials returns credentials for every authentication scheme.
func fakeCredentials() engine.Credentials {
	return engine.Credentials{
		Values: map[string]string{"token": Token, "value": Token, "username": Username, "password": Password},
		AWS:    credentials.NewStaticCredentialsProvider(AccessKey, "test-secret", ""),
	}
}
