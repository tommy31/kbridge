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

// Listed is one external object that the listing found, before it is read.
type Listed struct {
	// ID is the external name of the object.
	ID string
	// Err tells why this object, or its whole scope, could not be listed; the others still are.
	Err error
	// item holds the spec fields that the read operation needs.
	item map[string]any
}

// Discover lists the external objects of a resource and describes, for each, the managed resource that matches it.
// An item that the read finds absent, or that forProvider skips with null, is left out.
func (e *Engine) Discover(ctx context.Context, c Call) ([]Discovered, error) {
	listed, err := e.List(ctx, c)
	if err != nil {
		return nil, err
	}
	var out []Discovered
	for _, l := range listed {
		if found, keep := e.Describe(ctx, c, l); keep {
			out = append(out, found)
		}
	}
	return out, nil
}

// List finds the external objects of a resource with the listing calls alone, so that a caller reads only those it needs.
func (e *Engine) List(ctx context.Context, c Call) ([]Listed, error) {
	d := c.Resource.Spec.Discovery
	if d == nil {
		return nil, errors.New("resource has no discovery")
	}
	// The listing calls know no object yet.
	c.Vars.Spec, c.Vars.ID = nil, ""
	if d.Scope == nil {
		return e.listIn(ctx, c, nil)
	}
	scopes, err := e.list(ctx, c, "discovery scope", d.Scope.Steps, d.Scope.Items)
	if err != nil {
		return nil, err
	}
	var out []Listed
	for i, raw := range scopes {
		scope, ok := raw.(map[string]any)
		if !ok {
			out = append(out, Listed{Err: fmt.Errorf("discovery scope %d: got %T, want a map", i, raw)})
			continue
		}
		found, err := e.listIn(ctx, c, scope)
		if err != nil {
			// One scope that fails, such as a zone the token cannot read, leaves the others.
			out = append(out, Listed{Err: fmt.Errorf("discovery scope %d: %w", i, err)})
			continue
		}
		out = append(out, found...)
	}
	return out, nil
}

// listIn runs the listing in one scope, whose item is the spec of the listing calls, and names each object.
func (e *Engine) listIn(ctx context.Context, c Call, scope map[string]any) ([]Listed, error) {
	d := c.Resource.Spec.Discovery
	c.Vars.Spec = scope
	items, err := e.list(ctx, c, "discovery", d.Steps, d.Items)
	if err != nil {
		return nil, err
	}
	out := make([]Listed, 0, len(items))
	for i, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			out = append(out, Listed{Err: fmt.Errorf("discovery item %d: got %T, want a map", i, raw)})
			continue
		}
		c.Vars.Spec = item
		id, err := discoveredID(ctx, c)
		out = append(out, Listed{ID: id, Err: err, item: item})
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

// Describe reads one listed object and builds its managed resource; keep is false for an object to leave out.
func (e *Engine) Describe(ctx context.Context, c Call, l Listed) (found Discovered, keep bool) {
	if l.Err != nil {
		return Discovered{Err: l.Err}, true
	}
	d := c.Resource.Spec.Discovery
	id := l.ID
	found.ID = id
	c.Vars.Spec, c.Vars.ID = maps.Clone(l.item), id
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
