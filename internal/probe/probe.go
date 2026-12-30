// Package probe measures whether the routes of a cluster answer. It sends each of them one GET request, without any credential,
// follows no redirect, and keeps nothing of the answer but its status.
package probe

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"

	"kbridge/internal/topology"
)

const (
	// interval is the shortest time between two rounds. A round only starts when somebody looks at the map.
	interval = time.Minute
	// parallel bounds the requests sent at once.
	parallel = 8
	// firstWait bounds how long the first map waits for its measures.
	firstWait = 4 * time.Second
)

// Prober measures routes in rounds, and remembers the last one.
type Prober struct {
	now func() time.Time
	// connectWait and answerWait bound the two parts of a request, and retryWait separates the two that confirm an outage.
	connectWait, answerWait, retryWait time.Duration

	mu      sync.Mutex
	last    map[string]topology.Probe
	started time.Time
	round   chan struct{} // Closed at the end of the current round; nil before the first.
	running bool
	via     map[string]string // The way that worked for each route: "" is its own name.
}

// New returns a Prober that has measured nothing yet.
func New() *Prober {
	return &Prober{now: time.Now, connectWait: 3 * time.Second, answerWait: 10 * time.Second, retryWait: time.Second, last: map[string]topology.Probe{}, via: map[string]string{}}
}

// Measure returns the last measures, and starts a new round when they are old. A route that cannot be reached from here has none.
func (p *Prober) Measure(targets []topology.Target) map[string]topology.Probe {
	p.mu.Lock()
	first := p.started.IsZero()
	if !p.running && (first || p.now().Sub(p.started) >= interval) {
		p.running, p.started, p.round = true, p.now(), make(chan struct{})
		go p.measure(targets, p.round)
	}
	round := p.round
	p.mu.Unlock()
	if first {
		select {
		case <-round:
		case <-time.After(firstWait):
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.last)
}

// result is the outcome of one route.
type result struct {
	probe topology.Probe
	via   string
	// reached is false when no connection could be made.
	reached bool
}

func (p *Prober) measure(targets []topology.Target, done chan struct{}) {
	results := make([]result, len(targets))
	slots := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			results[i] = p.confirm(t)
			p.publish(t.Route, results[i]) // A slow route holds back no other.
		})
	}
	wg.Wait()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.judge(targets, results)
	p.running = false
	close(done)
}

// publish records the measure of a route that was reached.
func (p *Prober) publish(route string, r result) {
	if !r.reached {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.via[route] = r.via
	p.record(route, r.probe)
}

// record keeps a measure, and since when the route is down.
func (p *Prober) record(route string, probe topology.Probe) {
	if probe.Down {
		probe.Since = probe.At
		if before := p.last[route]; before.Down {
			probe.Since = before.Since
		}
	}
	p.last[route] = probe
}

// judge decides, at the end of a round, about the routes that could not be reached. It is an outage only for a route that was
// reached before, and while another one is: otherwise, the way from here is to blame.
func (p *Prober) judge(targets []topology.Target, results []result) {
	online := slices.ContainsFunc(results, func(r result) bool { return r.reached })
	current := map[string]bool{}
	for i, t := range targets {
		_, known := p.via[t.Route]
		switch {
		case results[i].reached:
		case known && online:
			p.record(t.Route, results[i].probe)
		default:
			continue
		}
		current[t.Route] = true
	}
	maps.DeleteFunc(p.last, func(route string, _ topology.Probe) bool { return !current[route] })
}

// confirm asks a route, and once more when it does not answer: one lost request is not an outage.
func (p *Prober) confirm(t topology.Target) result {
	r := p.ask(t)
	if !r.reached || r.probe.Down {
		time.Sleep(p.retryWait)
		r = p.ask(t)
	}
	return r
}

// ask tries the way that worked last, then the name of the route, then the addresses of its ingress controller.
func (p *Prober) ask(t topology.Target) result {
	p.mu.Lock()
	known, ok := p.via[t.Route]
	p.mu.Unlock()
	ways := append([]string{""}, t.Via...)
	if ok {
		ways = append([]string{known}, ways...)
	}
	var r result
	for _, way := range ways {
		if r = p.request(t, way); r.reached {
			return r
		}
	}
	return r
}

// wayError is a connection that led nowhere, or to something else than the route.
type wayError struct{ error }

func (p *Prober) request(t topology.Target, via string) result {
	ctx, cancel := context.WithTimeout(context.Background(), p.connectWait+p.answerWait)
	defer cancel()
	dialer := &net.Dialer{Timeout: p.connectWait}
	transport := &http.Transport{
		DisableKeepAlives: true, TLSHandshakeTimeout: p.connectWait, ResponseHeaderTimeout: p.answerWait,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if via != "" {
				address = via
			}
			conn, err := dialer.DialContext(ctx, network, address)
			if err != nil {
				return nil, wayError{err}
			}
			return conn, nil
		},
		// A name may lead to another machine, such as the router of a home network: the certificate tells. The address of the
		// controller is known, and may have a certificate of its own.
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: via != ""}, // #nosec G402 -- no credential is sent, and the answer is not read.
	}
	// A redirect is an answer. Following it could reach a login page, which counts the visits and blocks the ones that come too often.
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	start := time.Now()
	r := result{via: via, reached: true, probe: topology.Probe{At: p.now().UTC().Format(time.RFC3339)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.URL, http.NoBody)
	if err != nil {
		return result{}
	}
	req.Header.Set("User-Agent", "kbridge-ui")
	resp, err := client.Do(req)
	r.probe.Millis = time.Since(start).Milliseconds()
	if err != nil {
		var lost wayError
		var certificate *tls.CertificateVerificationError
		var network net.Error
		switch {
		case errors.As(err, &lost), errors.As(err, &certificate):
			r.reached = false
			r.probe.Answer = "no connection"
		case errors.As(err, &network) && network.Timeout():
			r.probe.Answer = fmt.Sprintf("no answer within %s", p.answerWait)
		default:
			r.probe.Answer = "connection closed without an answer"
		}
		r.probe.Down = true
		return r
	}
	_ = resp.Body.Close()
	r.probe.Answer = fmt.Sprintf("HTTP %d", resp.StatusCode)
	r.probe.Down = resp.StatusCode >= http.StatusInternalServerError
	refused := resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden
	next, err := resp.Location()
	elsewhere := err == nil && next.Hostname() != req.URL.Hostname()
	r.probe.Login = t.Login && (elsewhere || refused)
	return r
}
