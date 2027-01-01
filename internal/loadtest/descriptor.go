package loadtest

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"text/template"
	"time"

	"k8s.io/apimachinery/pkg/runtime/schema"
)

// ProviderName is the name of the Provider descriptor of the load test, which its ProviderConfig names.
const ProviderName = "loadtest"

// MinDriftInterval is the shortest spec.drift.interval that the descriptor validator accepts. The validator of the
// descriptor package holds the same value, and the unit tests check that it still does.
const MinDriftInterval = 30 * time.Second

// ItemGVK identifies the Item kind that the load test creates.
var ItemGVK = schema.GroupVersionKind{Group: "load.kbridge.io", Version: "v1alpha1", Kind: "Item"}

// templates holds the descriptor templates, which WriteDescriptors renders with a Shape.
//
//go:embed testdata/*.tmpl
var templates embed.FS

// descriptorFiles lists the templates and the descriptor file each one renders.
var descriptorFiles = []string{"provider", "item"}

// Shape holds the values that a load run varies in the descriptor set.
type Shape struct {
	// RPS is the sustained request rate that the provider allows for each ProviderConfig.
	RPS float64
	// Burst is the number of requests that the provider allows at once.
	Burst int
	// DriftInterval is the spec.drift.interval of the Item resource; descriptor.Load rejects values below MinDriftInterval.
	DriftInterval time.Duration
}

// Validate rejects the values that no descriptor can use. The drift interval minimum is left to descriptor.Load.
func (s Shape) Validate() error {
	switch {
	case s.RPS <= 0:
		return fmt.Errorf("rps must be greater than zero, got %v", s.RPS)
	case s.Burst < 1:
		return fmt.Errorf("burst must be at least 1, got %d", s.Burst)
	case s.DriftInterval <= 0:
		return fmt.Errorf("drift interval must be greater than zero, got %s", s.DriftInterval)
	}
	return nil
}

// WriteDescriptors renders the provider and resource descriptors of the load test with s into dir, which must exist.
func WriteDescriptors(dir string, s Shape) error {
	if err := s.Validate(); err != nil {
		return err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("descriptor directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("descriptor directory %s is not a directory", dir)
	}
	tmpl, err := template.ParseFS(templates, "testdata/*.tmpl")
	if err != nil {
		return fmt.Errorf("parse descriptor templates: %w", err)
	}
	data := map[string]any{"RPS": s.RPS, "Burst": s.Burst, "DriftInterval": s.DriftInterval.String()}
	for _, name := range descriptorFiles {
		if err := renderFile(dir, name, tmpl, data); err != nil {
			return err
		}
	}
	return nil
}

// renderFile writes the template name.yaml.tmpl, rendered with data, to name.yaml in dir.
func renderFile(dir, name string, tmpl *template.Template, data any) error {
	path := filepath.Join(dir, name+".yaml")
	// #nosec G304 -- the file lies in the directory that the caller named and is checked to exist.
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	if err := tmpl.ExecuteTemplate(f, name+".yaml.tmpl", data); err != nil {
		return errorsJoinClose(fmt.Errorf("render %s: %w", path, err), f)
	}
	return f.Close()
}

// errorsJoinClose closes f and returns err, with the close error added when closing fails too.
func errorsJoinClose(err error, f *os.File) error {
	if cerr := f.Close(); cerr != nil {
		return fmt.Errorf("%w; close: %w", err, cerr)
	}
	return err
}
