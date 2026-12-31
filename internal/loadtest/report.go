package loadtest

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"text/tabwriter"
	"time"
)

// Params is the configuration of one run, written with its results so that runs can be compared.
type Params struct {
	Objects   int      `json:"objects"`
	Scenarios []string `json:"scenarios"`
	Workers   int      `json:"workers"`
	RPS       float64  `json:"rps"`
	Burst     int      `json:"burst"`
	// KubeQPS and KubeBurst are the client-side limit of the controller on Kubernetes requests; 0 sets none, as the run command does.
	KubeQPS       float64 `json:"kubeQPS"`
	KubeBurst     int     `json:"kubeBurst"`
	DriftInterval string  `json:"driftInterval"`
	Latency       string  `json:"latency"`
	Quota         int     `json:"quota"`
	ErrorRate     float64 `json:"errorRate"`
	Seed          uint64  `json:"seed"`
}

// Window holds the rates of the measured window of a scenario, for the fake API and for the Kubernetes API.
type Window struct {
	Seconds               float64          `json:"seconds"`
	ProviderRequests      int64            `json:"providerRequests"`
	ProviderPeakPerSecond int64            `json:"providerPeakPerSecond"`
	ProviderMeanPerSecond float64          `json:"providerMeanPerSecond"`
	KubeRequests          int64            `json:"kubeRequests"`
	KubeMeanPerSecond     float64          `json:"kubeMeanPerSecond"`
	KubeByKey             map[string]int64 `json:"kubeByKey"`
}

// ProviderTotals are the requests that the fake API received during a whole scenario.
type ProviderTotals struct {
	Requests    int64            `json:"requests"`
	ByMethod    map[string]int64 `json:"byMethod"`
	ByStatus    map[int]int64    `json:"byStatus"`
	LiveObjects int              `json:"liveObjects"`
}

// KubeTotals are the Kubernetes API requests of the controller during a whole scenario.
type KubeTotals struct {
	Requests int64            `json:"requests"`
	ByKey    map[string]int64 `json:"byKey"`
}

// RuntimeStats are the costs of the controller process during a scenario.
type RuntimeStats struct {
	CPUSeconds           float64 `json:"cpuSeconds"`
	HeapInUsePeakMB      float64 `json:"heapInUsePeakMB"`
	HeapInUseEndMB       float64 `json:"heapInUseEndMB"`
	TotalAllocMB         float64 `json:"totalAllocMB"`
	PeakGoroutines       int     `json:"peakGoroutines"`
	PeakQueueDepth       float64 `json:"peakQueueDepth"`
	MeanQueueWaitSeconds float64 `json:"meanQueueWaitSeconds"`
}

// DriftStats describes the steady state of the drift scenario.
type DriftStats struct {
	IntervalSeconds     float64 `json:"intervalSeconds"`
	MaxAgeSeconds       float64 `json:"maxAgeSeconds"`
	ObjectsReadInWindow int     `json:"objectsReadInWindow"`
	LaggingObjects      int     `json:"laggingObjects"`
}

// RestartStats describes the burst after the controller restarts with existing objects.
type RestartStats struct {
	// ReconciledOnceSeconds is the time from the restart until every object was read, or until the timeout.
	ReconciledOnceSeconds float64 `json:"reconciledOnceSeconds"`
	// ReconciledObjects counts the objects that the new controller read, at the end of the window.
	ReconciledObjects int `json:"reconciledObjects"`
}

// ThrottleStats describes the scenario where the provider quota is below the client rate limit.
type ThrottleStats struct {
	QuotaRPS         int     `json:"quotaRPS"`
	ClientRPS        float64 `json:"clientRPS"`
	Throttled        int64   `json:"throttled429"`
	RetriesPerObject float64 `json:"retriesPerObject"`
}

// AdoptStats describes the cost of the adoption of existing objects.
type AdoptStats struct {
	ProviderRequestsPerObject float64 `json:"providerRequestsPerObject"`
	KubeRequestsPerObject     float64 `json:"kubeRequestsPerObject"`
}

// Result is the measurement of one scenario.
type Result struct {
	Scenario    string  `json:"scenario"`
	Objects     int     `json:"objects"`
	WallSeconds float64 `json:"wallSeconds"`
	// ConvergenceSeconds is the time until every object was synced, or until the scenario timeout when Converged is false.
	ConvergenceSeconds float64 `json:"convergenceSeconds"`
	Converged          bool    `json:"converged"`
	// Unsynced counts the objects that were not synced when a scenario timed out, and UnsyncedReasons gives the reason
	// of their Synced condition.
	Unsynced        int            `json:"unsynced,omitempty"`
	UnsyncedReasons map[string]int `json:"unsyncedReasons,omitempty"`
	Window          Window         `json:"window"`
	Provider        ProviderTotals `json:"provider"`
	Kubernetes      KubeTotals     `json:"kubernetes"`
	Runtime         RuntimeStats   `json:"runtime"`
	Drift           *DriftStats    `json:"drift,omitempty"`
	Restart         *RestartStats  `json:"restart,omitempty"`
	Throttle        *ThrottleStats `json:"throttle,omitempty"`
	Adopt           *AdoptStats    `json:"adopt,omitempty"`
}

// Report is the output of one run: its host, its parameters and the results of its scenarios.
type Report struct {
	Started   time.Time `json:"started"`
	GoVersion string    `json:"goVersion"`
	GOOS      string    `json:"goos"`
	GOARCH    string    `json:"goarch"`
	NumCPU    int       `json:"numCPU"`
	Params    Params    `json:"params"`
	Results   []Result  `json:"results"`
}

// NewReport returns an empty report for params, with the host it runs on.
func NewReport(params Params) Report {
	return Report{
		Started:   time.Now().UTC(),
		GoVersion: runtime.Version(),
		GOOS:      runtime.GOOS,
		GOARCH:    runtime.GOARCH,
		NumCPU:    runtime.NumCPU(),
		Params:    params,
	}
}

// WriteJSON writes the report to path as indented JSON; the directory of path must exist.
func WriteJSON(path string, rep Report) error {
	info, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("output directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("output directory of %s is not a directory", path)
	}
	// #nosec G304 -- the path is the output file that the caller asked for.
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		return errorsJoinClose(fmt.Errorf("write %s: %w", path, err), f)
	}
	return f.Close()
}

// WriteTable writes one row per scenario, then the figures that only one scenario has.
func WriteTable(w io.Writer, rep Report) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	if _, err := fmt.Fprintln(tw, "scenario\tobjects\tconverge s\twindow s\tpeak req/s\tmean req/s\tprovider req\tkube req\tkube req/s\theap peak MB\tcpu s\twall s\t"); err != nil {
		return err
	}
	for _, r := range rep.Results {
		if _, err := fmt.Fprintf(tw, "%s\t%d\t%.2f\t%.2f\t%d\t%.2f\t%d\t%d\t%.2f\t%.1f\t%.2f\t%.2f\t\n",
			r.Scenario, r.Objects, r.ConvergenceSeconds, r.Window.Seconds, r.Window.ProviderPeakPerSecond,
			r.Window.ProviderMeanPerSecond, r.Provider.Requests, r.Kubernetes.Requests, r.Window.KubeMeanPerSecond,
			r.Runtime.HeapInUsePeakMB, r.Runtime.CPUSeconds, r.WallSeconds); err != nil {
			return err
		}
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, r := range rep.Results {
		for _, line := range details(r) {
			if _, err := fmt.Fprintf(w, "%s: %s\n", r.Scenario, line); err != nil {
				return err
			}
		}
	}
	return nil
}

// details describes the figures that only the scenario r has.
func details(r Result) []string {
	var out []string
	if d := r.Drift; d != nil {
		out = append(out, fmt.Sprintf("interval %.0fs, read in window %d of %d, lagging (older than %.0fs) %d",
			d.IntervalSeconds, d.ObjectsReadInWindow, r.Objects, d.MaxAgeSeconds, d.LaggingObjects))
	}
	if !r.Converged {
		out = append(out, fmt.Sprintf("not converged: %d objects unsynced, by reason %v", r.Unsynced, r.UnsyncedReasons))
	}
	if s := r.Restart; s != nil {
		out = append(out, fmt.Sprintf("%d of %d objects reconciled once, after %.2fs", s.ReconciledObjects, r.Objects, s.ReconciledOnceSeconds))
	}
	if t := r.Throttle; t != nil {
		out = append(out, fmt.Sprintf("quota %d/s under client %.1f/s: 429 %d, retries per object %.2f",
			t.QuotaRPS, t.ClientRPS, t.Throttled, t.RetriesPerObject))
	}
	if a := r.Adopt; a != nil {
		out = append(out, fmt.Sprintf("provider requests per object %.1f, kube requests per object %.1f",
			a.ProviderRequestsPerObject, a.KubeRequestsPerObject))
	}
	return out
}
