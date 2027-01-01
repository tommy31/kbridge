package loadtest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sampleReport returns a report with one result of every scenario kind.
func sampleReport() Report {
	rep := NewReport(Params{Objects: 10, Scenarios: []string{"create"}, Workers: 4, RPS: 5, Burst: 10})
	rep.Results = []Result{
		{Scenario: "create", Objects: 10, ConvergenceSeconds: 1.5, Window: Window{Seconds: 1.5, ProviderPeakPerSecond: 9},
			Provider: ProviderTotals{Requests: 30}, Runtime: RuntimeStats{HeapInUsePeakMB: 12.3, CPUSeconds: 0.4}},
		{Scenario: "drift", Objects: 10, Drift: &DriftStats{IntervalSeconds: 30, MaxAgeSeconds: 36, ObjectsReadInWindow: 10}},
		{Scenario: "restart", Objects: 10, Converged: true, Restart: &RestartStats{ReconciledOnceSeconds: 2, ReconciledObjects: 10}},
		{Scenario: "stuck", Objects: 10, Unsynced: 4, UnsyncedReasons: map[string]int{"CreatePending": 4}},
		{Scenario: "throttle", Objects: 10, Throttle: &ThrottleStats{QuotaRPS: 3, ClientRPS: 5, Throttled: 4, RetriesPerObject: 0.4}},
		{Scenario: "adopt", Objects: 10, Adopt: &AdoptStats{ProviderRequestsPerObject: 11, KubeRequestsPerObject: 2}},
	}
	return rep
}

// TestNewReportRecordsHost fills the host fields of a report.
func TestNewReportRecordsHost(t *testing.T) {
	rep := NewReport(Params{Objects: 1})
	if rep.GoVersion == "" || rep.GOOS == "" || rep.GOARCH == "" || rep.NumCPU < 1 || rep.Started.IsZero() {
		t.Fatalf("host fields are empty: %+v", rep)
	}
	if rep.Params.Objects != 1 {
		t.Fatalf("params %+v", rep.Params)
	}
}

// TestWriteJSONRoundTrips writes a report and reads it back with the same values.
func TestWriteJSONRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.json")
	rep := sampleReport()
	if err := WriteJSON(path, rep); err != nil {
		t.Fatal(err)
	}
	// #nosec G304 -- the test reads the file that it wrote.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var back Report
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("written file is not JSON: %v", err)
	}
	if len(back.Results) != len(rep.Results) || back.Results[0].Provider.Requests != 30 || back.Params.Objects != 10 {
		t.Fatalf("read back %+v", back)
	}
}

// TestWriteJSONRefusesMissingDirectory reports a path whose directory does not exist.
func TestWriteJSONRefusesMissingDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "out.json")
	if err := WriteJSON(path, sampleReport()); err == nil {
		t.Fatal("a path in a missing directory was accepted")
	}
}

// TestWriteJSONRefusesFileAsDirectory reports a parent path that is a file.
func TestWriteJSONRefusesFileAsDirectory(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "plain")
	if err := os.WriteFile(parent, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(filepath.Join(parent, "out.json"), sampleReport()); err == nil {
		t.Fatal("a file was accepted as the parent directory")
	}
}

// TestWriteJSONRefusesUnwritablePath reports the failure to create the file.
func TestWriteJSONRefusesUnwritablePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "taken")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(path, sampleReport()); err == nil {
		t.Fatal("a directory was accepted as the output file")
	}
}

// TestWriteTableShowsEveryScenario prints a row for each scenario and the figures that only some of them have.
func TestWriteTableShowsEveryScenario(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteTable(&buf, sampleReport()); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"scenario", "create", "drift: interval 30s, read in window 10 of 10",
		"restart: 10 of 10 objects reconciled once, after 2.00s",
		"stuck: not converged: 4 objects unsynced, by reason map[CreatePending:4]",
		"throttle: quota 3/s under client 5.0/s: 429 4, retries per object 0.40",
		"adopt: provider requests per object 11.0, kube requests per object 2.0",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("table lacks %q:\n%s", want, out)
		}
	}
}

// TestDetailsEmptyForPlainScenario has no detail line for a scenario without extra figures.
func TestDetailsEmptyForPlainScenario(t *testing.T) {
	if got := details(Result{Scenario: "create", Converged: true}); len(got) != 0 {
		t.Fatalf("details of a plain scenario: %v", got)
	}
}
