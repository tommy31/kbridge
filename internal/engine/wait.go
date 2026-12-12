package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"kbridge/internal/descriptor"
)

// wait polls until the work a step started is over; vars.Response holds the response of that step.
func (e *Engine) wait(ctx context.Context, c Call, w *descriptor.Wait, vars descriptor.Vars) error {
	if w.When != nil {
		ok, err := w.When.EvalBool(ctx, vars)
		if err != nil || !ok {
			return err
		}
	}
	values, err := evalAll(ctx, w.Params, vars)
	if err != nil {
		return fmt.Errorf("param %w", err)
	}
	c.pathValues = values
	// The deadline bounds the pauses only, so that a poll in flight never reads as slow work.
	deadline := time.Now().Add(w.Timeout.Duration)
	for {
		over, err := e.poll(ctx, c, w, vars)
		if err != nil || over {
			return err
		}
		if time.Until(deadline) < w.Interval.Duration {
			return fmt.Errorf("not over after %s", w.Timeout.Duration)
		}
		if err := pause(ctx, w.Interval.Duration); err != nil {
			return err
		}
	}
}

// poll reads the progress once and reports whether the work is over.
func (e *Engine) poll(ctx context.Context, c Call, w *descriptor.Wait, vars descriptor.Vars) (bool, error) {
	res, err := e.send(ctx, c, w.Poll(), vars)
	if err != nil {
		return false, err
	}
	vars.Response = res
	if w.Failed != nil {
		failed, err := w.Failed.EvalBool(ctx, vars)
		if err != nil {
			return false, err
		}
		if failed {
			return false, errors.New(failure(ctx, w, vars))
		}
	}
	return w.Done.EvalBool(ctx, vars)
}

// failure describes failed work with the message expression of the wait.
func failure(ctx context.Context, w *descriptor.Wait, vars descriptor.Vars) string {
	if w.Message == nil {
		return "the awaited work failed"
	}
	msg, err := w.Message.EvalString(ctx, vars)
	if err != nil {
		return fmt.Sprintf("message expression failed: %v", err)
	}
	return msg
}

// pause sleeps between two polls and stops early with the context.
func pause(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
