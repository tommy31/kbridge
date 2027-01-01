package loadtest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kbridge/internal/descriptor"
)

// validShape is a shape that descriptor.Load accepts.
var validShape = Shape{RPS: 5, Burst: 10, DriftInterval: MinDriftInterval}

// TestWriteDescriptorsLoads renders the descriptors and checks that the validator of the descriptor package accepts them,
// with the names and the kind that the scenario runner uses.
func TestWriteDescriptorsLoads(t *testing.T) {
	dir := t.TempDir()
	if err := WriteDescriptors(dir, validShape); err != nil {
		t.Fatal(err)
	}
	set, err := descriptor.Load(dir, nil)
	if err != nil {
		t.Fatalf("load rendered descriptors: %v", err)
	}
	if len(set.Resources) != 1 {
		t.Fatalf("%d resources, want 1", len(set.Resources))
	}
	res := set.Resources[0]
	if res.Key() != ProviderName+"/item" {
		t.Fatalf("resource key %q", res.Key())
	}
	c := res.Spec.CRD
	if c.Group != ItemGVK.Group || c.Version != ItemGVK.Version || c.Kind != ItemGVK.Kind {
		t.Fatalf("CRD %+v does not match ItemGVK %v", c, ItemGVK)
	}
	if p := res.Provider().Spec; p.RateLimit.RPS != 5 || p.RateLimit.Burst != 10 {
		t.Fatalf("rate limit %+v, want rps 5 burst 10", p.RateLimit)
	}
	if res.Spec.Drift.Interval.Duration != MinDriftInterval {
		t.Fatalf("drift interval %s", res.Spec.Drift.Interval.Duration)
	}
}

// TestWriteDescriptorsFollowsShape renders a fractional rate and a longer drift interval.
func TestWriteDescriptorsFollowsShape(t *testing.T) {
	dir := t.TempDir()
	if err := WriteDescriptors(dir, Shape{RPS: 0.5, Burst: 1, DriftInterval: 90 * time.Second}); err != nil {
		t.Fatal(err)
	}
	set, err := descriptor.Load(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := set.Resources[0]
	if res.Provider().Spec.RateLimit.RPS != 0.5 || res.Spec.Drift.Interval.Duration != 90*time.Second {
		t.Fatalf("rendered values do not follow the shape: %+v %s", res.Provider().Spec.RateLimit, res.Spec.Drift.Interval.Duration)
	}
}

// TestMinDriftIntervalMatchesValidator shows that the validator refuses one second under MinDriftInterval.
func TestMinDriftIntervalMatchesValidator(t *testing.T) {
	dir := t.TempDir()
	short := Shape{RPS: 5, Burst: 10, DriftInterval: MinDriftInterval - time.Second}
	if err := WriteDescriptors(dir, short); err != nil {
		t.Fatal(err)
	}
	_, err := descriptor.Load(dir, nil)
	if err == nil || !strings.Contains(err.Error(), MinDriftInterval.String()) {
		t.Fatalf("load with a drift interval of %s: error %v, want the minimum %s", short.DriftInterval, err, MinDriftInterval)
	}
}

// TestShapeValidate rejects the values that no descriptor can use.
func TestShapeValidate(t *testing.T) {
	cases := map[string]struct {
		shape   Shape
		wantErr bool
	}{
		"valid":          {shape: validShape},
		"zero rps":       {shape: Shape{RPS: 0, Burst: 1, DriftInterval: time.Minute}, wantErr: true},
		"zero burst":     {shape: Shape{RPS: 1, Burst: 0, DriftInterval: time.Minute}, wantErr: true},
		"zero drift":     {shape: Shape{RPS: 1, Burst: 1}, wantErr: true},
		"negative drift": {shape: Shape{RPS: 1, Burst: 1, DriftInterval: -time.Second}, wantErr: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if err := tc.shape.Validate(); (err != nil) != tc.wantErr {
				t.Fatalf("Validate error = %v, want error %v", err, tc.wantErr)
			}
		})
	}
}

// TestWriteDescriptorsRefusesBadDirectory checks that the directory exists and is a directory before anything is written.
func TestWriteDescriptorsRefusesBadDirectory(t *testing.T) {
	if err := WriteDescriptors(filepath.Join(t.TempDir(), "missing"), validShape); err == nil {
		t.Fatal("a missing directory was accepted")
	}
	file := filepath.Join(t.TempDir(), "plain")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteDescriptors(file, validShape); err == nil {
		t.Fatal("a file was accepted as the directory")
	}
	if err := WriteDescriptors(t.TempDir(), Shape{}); err == nil {
		t.Fatal("an invalid shape was accepted")
	}
}

// TestWriteDescriptorsRefusesUnwritableFile reports the failure to create a descriptor file.
func TestWriteDescriptorsRefusesUnwritableFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "provider.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteDescriptors(dir, validShape); err == nil {
		t.Fatal("a directory in the place of a descriptor file was accepted")
	}
}
