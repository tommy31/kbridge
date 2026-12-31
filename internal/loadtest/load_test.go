//go:build load

package loadtest

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"strings"
	"testing"
	"time"
)

// The flags of the run. The profile flags are not named -cpuprofile and -memprofile, which the testing package defines.
var (
	flagObjects       = flag.Int("objects", 100, "managed objects per scenario")
	flagScenarios     = flag.String("scenario", "create,drift,restart,throttle,adopt", "comma-separated scenarios to run")
	flagWorkers       = flag.Int("workers", 4, "concurrent reconciles per resource kind")
	flagRPS           = flag.Float64("rps", 10, "provider rate limit in requests per second, per ProviderConfig")
	flagBurst         = flag.Int("burst", 20, "provider rate limit burst")
	flagDriftInterval = flag.Duration("drift-interval", MinDriftInterval, "spec.drift.interval of the Item resource, at least 30s")
	flagKubeQPS       = flag.Float64("kube-qps", 0, "client-side limit of the controller on Kubernetes requests per second; 0 sets none, as the run command does")
	flagKubeBurst     = flag.Int("kube-burst", 0, "burst of the client-side limit on Kubernetes requests; used with -kube-qps")
	flagLatency       = flag.Duration("latency", 0, "artificial latency of each fake API request")
	flagQuota         = flag.Int("quota", 5, "fake API requests per second above which it answers 429, in the throttle scenario")
	flagErrorRate     = flag.Float64("error-rate", 0, "fraction of fake API requests answered 503, in [0, 1)")
	flagSeed          = flag.Uint64("seed", 1, "seed of the fake API random draws")
	flagTimeout       = flag.Duration("scenario-timeout", 20*time.Minute, "time limit of each scenario")
	flagOut           = flag.String("out", "", "path of the JSON report; empty writes no file")
	flagPprofCPU      = flag.String("pprof-cpu", "", "path of a CPU profile covering the selected scenarios")
	flagPprofMem      = flag.String("pprof-mem", "", "path of a heap profile written after the selected scenarios")
	flagLogs          = flag.Bool("log", false, "write every controller log message to stderr, not only the errors")
)

// runParams is the checked configuration of one run.
type runParams struct {
	objects       int
	scenarios     []string
	workers       int
	rps           float64
	burst         int
	kubeQPS       float64
	kubeBurst     int
	driftInterval time.Duration
	latency       time.Duration
	quota         int
	errorRate     float64
	seed          uint64
	timeout       time.Duration
	out           string
	cpuProfile    string
	memProfile    string
	logs          bool
}

// report returns the parameters as they are written next to the results.
func (p runParams) report() Params {
	return Params{
		Objects: p.objects, Scenarios: p.scenarios, Workers: p.workers, RPS: p.rps, Burst: p.burst,
		KubeQPS: p.kubeQPS, KubeBurst: p.kubeBurst,
		DriftInterval: p.driftInterval.String(), Latency: p.latency.String(), Quota: p.quota,
		ErrorRate: p.errorRate, Seed: p.seed,
	}
}

// parseRunParams reads the flags and rejects the combinations that no scenario can run.
func parseRunParams() (runParams, error) {
	p := runParams{
		objects: *flagObjects, workers: *flagWorkers, rps: *flagRPS, burst: *flagBurst,
		kubeQPS: *flagKubeQPS, kubeBurst: *flagKubeBurst,
		driftInterval: *flagDriftInterval, latency: *flagLatency, quota: *flagQuota, errorRate: *flagErrorRate,
		seed: *flagSeed, timeout: *flagTimeout, out: *flagOut, cpuProfile: *flagPprofCPU, memProfile: *flagPprofMem,
		logs: *flagLogs,
	}
	names, err := scenarioNames(*flagScenarios)
	if err != nil {
		return runParams{}, err
	}
	p.scenarios = names
	if p.objects < 1 || p.workers < 1 || p.timeout <= 0 {
		return runParams{}, errors.New("objects and workers must be at least 1, and scenario-timeout must be positive")
	}
	if err := (Shape{RPS: p.rps, Burst: p.burst, DriftInterval: p.driftInterval}).Validate(); err != nil {
		return runParams{}, err
	}
	if err := checkQuota(p); err != nil {
		return runParams{}, err
	}
	return p, nil
}

// scenarioNames splits the -scenario flag and checks that each name is known.
func scenarioNames(list string) ([]string, error) {
	var names []string
	for _, name := range strings.Split(list, ",") {
		name = strings.TrimSpace(name)
		if _, ok := scenarios[name]; !ok {
			return nil, fmt.Errorf("unknown scenario %q; the scenarios are create, drift, restart, throttle and adopt", name)
		}
		names = append(names, name)
	}
	return names, nil
}

// checkQuota requires a quota below the client rate limit when the throttle scenario runs, because otherwise nothing
// is throttled.
func checkQuota(p runParams) error {
	for _, name := range p.scenarios {
		if name == "throttle" && (p.quota < 1 || float64(p.quota) >= p.rps) {
			return fmt.Errorf("the throttle scenario needs -quota between 1 and the -rps value %v, got %d", p.rps, p.quota)
		}
	}
	return nil
}

// TestLoad runs the selected scenarios, prints their table and writes the JSON report when -out is set. It needs
// envtest, so KUBEBUILDER_ASSETS must name its binaries:
//
//	KUBEBUILDER_ASSETS="$(go run sigs.k8s.io/controller-runtime/tools/setup-envtest@v0.25.3 use 1.37.0 -p path)" \
//	  go test -tags load -run TestLoad -timeout 120m ./internal/loadtest -args -objects=1000 -scenario=create,drift
func TestLoad(t *testing.T) {
	p, err := parseRunParams()
	must(t, err)
	startProfiles(t, p)
	rep := NewReport(p.report())
	for _, name := range p.scenarios {
		t.Run(name, func(t *testing.T) {
			rep.Results = append(rep.Results, runScenario(t, p, name))
		})
	}
	must(t, WriteTable(os.Stdout, rep))
	if p.out != "" {
		must(t, WriteJSON(p.out, rep))
		t.Logf("report written to %s", p.out)
	}
}

// runScenario runs one scenario on its own API server and fake API, and returns what it measured.
func runScenario(t *testing.T, p runParams, name string) Result {
	t.Helper()
	h := newHarness(t, p, name)
	sampler := NewSampler(workqueueRegistry)
	samplerCtx, stopSampler := context.WithCancel(h.ctx)
	defer stopSampler()
	samplerDone := make(chan error, 1)
	go func() { samplerDone <- sampler.Run(samplerCtx, sampleEvery) }()

	res := Result{Scenario: name, Objects: p.objects}
	start := markProcess(t)
	began := time.Now()
	must(t, scenarios[name](h, &res))
	res.WallSeconds = time.Since(began).Seconds()
	stopSampler()
	must(t, <-samplerDone)
	if !h.windowFrom.IsZero() && h.windowTo.IsZero() {
		h.endWindow()
	}

	h.fillWindow(&res)
	h.fillTotals(&res)
	fillRuntime(t, &res, start, sampler.Peaks())
	return res
}

// startProfiles starts the CPU profile, and opens the heap profile to be written when the test ends.
func startProfiles(t *testing.T, p runParams) {
	t.Helper()
	if p.cpuProfile != "" {
		f, err := os.Create(p.cpuProfile)
		must(t, err)
		must(t, pprof.StartCPUProfile(f))
		t.Cleanup(func() {
			pprof.StopCPUProfile()
			if err := f.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	if p.memProfile != "" {
		f, err := os.Create(p.memProfile)
		must(t, err)
		t.Cleanup(func() { writeHeapProfile(t, f) })
	}
}

// writeHeapProfile collects the garbage, writes the heap profile to f and closes it.
func writeHeapProfile(t *testing.T, f *os.File) {
	t.Helper()
	runtime.GC()
	if err := pprof.WriteHeapProfile(f); err != nil {
		t.Error(err)
	}
	if err := f.Close(); err != nil {
		t.Error(err)
	}
}
