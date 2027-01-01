//go:build load

package loadtest

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// scenarios maps the name of each scenario to its run.
var scenarios = map[string]scenarioFunc{
	"create":   runCreate,
	"drift":    runDrift,
	"restart":  runRestart,
	"throttle": runThrottle,
	"adopt":    runAdopt,
}

// runCreate creates every object at once and measures the time until all are synced.
func runCreate(h *harness, res *Result) error {
	if err := h.startController(); err != nil {
		return err
	}
	h.beginWindow()
	if err := h.createItems(false); err != nil {
		return err
	}
	return h.finishSync(res, h.windowFrom, h.p.objects)
}

// runDrift converges the objects, then measures two drift intervals after one interval of warm-up. Each object should be
// read in every interval, so an object whose last read is older than 1.2 intervals at the end of the window is lagging.
func runDrift(h *harness, res *Result) error {
	if err := h.startController(); err != nil {
		return err
	}
	start := time.Now()
	if err := h.createItems(false); err != nil {
		return err
	}
	if err := h.finishSync(res, start, h.p.objects); err != nil || !res.Converged {
		return err
	}
	interval := h.p.driftInterval
	if err := h.sleepUntil(time.Now().Add(interval)); err != nil {
		return err
	}
	h.beginWindow()
	if err := h.sleepUntil(h.windowFrom.Add(2 * interval)); err != nil {
		return err
	}
	h.endWindow()
	maxAge := interval + interval/5
	st := h.fake.ReadStats(h.windowFrom, h.windowTo, maxAge)
	res.Drift = &DriftStats{
		IntervalSeconds:     interval.Seconds(),
		MaxAgeSeconds:       maxAge.Seconds(),
		ObjectsReadInWindow: st.ReadSince,
		LaggingObjects:      st.Stale,
	}
	return nil
}

// runRestart converges the objects, stops the controller, then starts a new one and measures until every object has
// been read by the new controller once, or until the scenario timeout.
func runRestart(h *harness, res *Result) error {
	if err := h.startController(); err != nil {
		return err
	}
	start := time.Now()
	if err := h.createItems(false); err != nil {
		return err
	}
	if err := h.finishSync(res, start, h.p.objects); err != nil || !res.Converged {
		return err
	}
	if err := h.stopController(); err != nil {
		return err
	}
	h.beginWindow()
	if err := h.startController(); err != nil {
		return err
	}
	var read int
	err := h.waitUntil(pollEvery, func() (bool, error) {
		read = h.fake.ReadStats(h.windowFrom, time.Now(), time.Hour).ReadSince
		return read == h.p.objects, nil
	})
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	h.endWindow()
	res.Restart = &RestartStats{ReconciledOnceSeconds: h.windowTo.Sub(h.windowFrom).Seconds(), ReconciledObjects: read}
	return nil
}

// runThrottle converges the objects while the fake API quota is below the client rate limit, and counts the 429 answers.
func runThrottle(h *harness, res *Result) error {
	if err := h.startController(); err != nil {
		return err
	}
	h.beginWindow()
	if err := h.createItems(false); err != nil {
		return err
	}
	if err := h.finishSync(res, h.windowFrom, h.p.objects); err != nil {
		return err
	}
	h.endWindow()
	throttled := h.fake.Stats().ByStatus[http.StatusTooManyRequests]
	res.Throttle = &ThrottleStats{
		QuotaRPS:         h.p.quota,
		ClientRPS:        h.p.rps,
		Throttled:        throttled,
		RetriesPerObject: float64(throttled) / float64(h.p.objects),
	}
	return nil
}

// runAdopt creates the external objects, then one managed Item per external object with the adopt annotation, and
// measures the requests that the convergence costs per object.
func runAdopt(h *harness, res *Result) error {
	h.seedExternal()
	if err := h.startController(); err != nil {
		return err
	}
	h.beginWindow()
	if err := h.createItems(true); err != nil {
		return err
	}
	if err := h.finishSync(res, h.windowFrom, h.p.objects); err != nil {
		return err
	}
	h.endWindow()
	n := float64(h.p.objects)
	providerRequests := h.fake.Window(h.windowFrom, h.windowTo).Requests
	kubeRequests := h.kubeTo.Since(h.kubeFrom).Total
	res.Adopt = &AdoptStats{
		ProviderRequestsPerObject: float64(providerRequests) / n,
		KubeRequestsPerObject:     float64(kubeRequests) / n,
	}
	return nil
}
