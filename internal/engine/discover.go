package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"kbridge/internal/descriptor"
)

// Discovered is one external object that discovery found, with the managed resource that would take it over.
type Discovered struct {
	// ID is the external name of the object.
	ID string
	// Name is the name the descriptor proposes for the managed resource, before any cleaning.
	Name string
	// ForProvider is the spec.forProvider that matches the object as it is.
	ForProvider map[string]any
	// Err tells why this object could not be described; the other objects are still listed.
	Err error
}

// Discover lists the external objects of a resource and describes, for each, the managed resource that matches it.
// An item that the read finds absent, or that forProvider skips with null, is left out.
func (e *Engine) Discover(ctx context.Context, c Call) ([]Discovered, error) {
	d := c.Resource.Spec.Discovery
	if d == nil {
		return nil, errors.New("resource has no discovery")
	}
	// The listing calls know no object yet.
	c.Vars.Spec, c.Vars.ID = nil, ""
	if d.Scope == nil {
		return e.discoverIn(ctx, c, nil)
	}
	scopes, err := e.list(ctx, c, "discovery scope", d.Scope.Steps, d.Scope.Items)
	if err != nil {
		return nil, err
	}
	var out []Discovered
	for i, raw := range scopes {
		scope, ok := raw.(map[string]any)
		if !ok {
			out = append(out, Discovered{Err: fmt.Errorf("discovery scope %d: got %T, want a map", i, raw)})
			continue
		}
		found, err := e.discoverIn(ctx, c, scope)
		if err != nil {
			// One scope that fails, such as a zone the token cannot read, leaves the others.
			out = append(out, Discovered{Err: fmt.Errorf("discovery scope %d: %w", i, err)})
			continue
		}
		out = append(out, found...)
	}
	return out, nil
}

// discoverIn runs the listing in one scope, whose item is the spec of the listing calls, and describes each object.
func (e *Engine) discoverIn(ctx context.Context, c Call, scope map[string]any) ([]Discovered, error) {
	d := c.Resource.Spec.Discovery
	c.Vars.Spec = scope
	items, err := e.list(ctx, c, "discovery", d.Steps, d.Items)
	if err != nil {
		return nil, err
	}
	var out []Discovered
	for i, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			out = append(out, Discovered{Err: fmt.Errorf("discovery item %d: got %T, want a map", i, raw)})
			continue
		}
		found, keep := e.describe(ctx, c, item)
		if keep {
			out = append(out, found)
		}
	}
	return out, nil
}

// list runs listing steps, through the discovery endpoint when there is one, and evaluates the list they give.
func (e *Engine) list(ctx context.Context, c Call, op string, steps []descriptor.Step, items *descriptor.Expr) ([]any, error) {
	c.endpoint = c.Resource.Spec.Discovery.EndpointTemplate()
	results, err := e.run(ctx, c, op, steps)
	if err != nil {
		return nil, err
	}
	vars := c.Vars
	vars.Steps = results
	v, err := items.Eval(ctx, vars)
	if err != nil {
		return nil, fmt.Errorf("%s items: %w", op, err)
	}
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%s items: got %T, want a list", op, v)
	}
	return list, nil
}

// describe reads one item and builds its managed resource; keep is false for an object to leave out.
func (e *Engine) describe(ctx context.Context, c Call, item map[string]any) (found Discovered, keep bool) {
	d := c.Resource.Spec.Discovery
	c.Vars.Spec = maps.Clone(item)
	id, err := discoveredID(ctx, c)
	if err != nil {
		return Discovered{Err: err}, true
	}
	found.ID = id
	c.Vars.ID = id
	obs, err := e.Read(ctx, c)
	if err != nil {
		found.Err = fmt.Errorf("read %s: %w", id, err)
		return found, true
	}
	if !obs.Exists {
		return found, false
	}
	vars := c.Vars
	vars.Observed = obs.State
	v, err := d.ForProvider.Eval(ctx, vars)
	switch {
	case err != nil:
		found.Err = fmt.Errorf("discovery forProvider of %s: %w", id, err)
		return found, true
	case v == nil:
		return found, false
	}
	fp, ok := v.(map[string]any)
	if !ok {
		found.Err = fmt.Errorf("discovery forProvider of %s: got %T, want a map or null", id, v)
		return found, true
	}
	found.ForProvider = fp
	found.Name = id
	if d.Name != nil {
		if found.Name, err = d.Name.EvalString(ctx, vars); err != nil {
			found.Err = fmt.Errorf("discovery name of %s: %w", id, err)
		}
	}
	return found, true
}

// discoveredID evaluates the discovery id, or the create id that derives the external name from the spec.
func discoveredID(ctx context.Context, c Call) (string, error) {
	d := c.Resource.Spec.Discovery
	if d.ID == nil {
		id, err := ExternalName(ctx, c)
		if err != nil {
			return "", fmt.Errorf("discovery item: %w", err)
		}
		return id, nil
	}
	id, err := d.ID.EvalString(ctx, c.Vars)
	switch {
	case err != nil:
		return "", fmt.Errorf("discovery id: %w", err)
	case id == "":
		return "", errors.New("discovery id: empty external name")
	}
	return id, nil
}
