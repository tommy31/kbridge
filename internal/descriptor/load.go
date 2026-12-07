package descriptor

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cel.dev/cel-go/cel"
	"sigs.k8s.io/yaml"
)

// Set is the validated collection of descriptors enabled for one controller instance.
type Set struct {
	Providers map[string]*Provider
	Resources []*Resource
	// Tests holds the ResourceTest documents of the selected resources.
	Tests []*ResourceTest
}

// catalog indexes decoded documents before validation.
type catalog struct {
	providers map[string]*Provider
	resources map[string]*Resource // keyed by provider/name
	tests     []*ResourceTest
}

// Load reads every descriptor under dir, validates them and keeps the resources named in
// enabled as "provider/resource", or every resource when enabled is empty.
func Load(dir string, enabled []string) (*Set, error) {
	if err := checkDir(dir); err != nil {
		return nil, err
	}
	c, err := readAll(dir)
	if err != nil {
		return nil, err
	}
	selected, err := c.selectResources(enabled)
	if err != nil {
		return nil, err
	}
	env, err := newEnv()
	if err != nil {
		return nil, fmt.Errorf("build CEL environment: %w", err)
	}
	if err := validateAll(env, c.providers, selected); err != nil {
		return nil, err
	}
	tests, err := c.selectTests(selected)
	if err != nil {
		return nil, err
	}
	return &Set{Providers: c.providers, Resources: selected, Tests: tests}, nil
}

// selectTests validates every test against all the resources, so that a test of a resource
// left out of the selection still fails on a typo, and keeps the tests of the selected ones.
func (c *catalog) selectTests(selected []*Resource) ([]*ResourceTest, error) {
	var errs []error
	var out []*ResourceTest
	for _, rt := range c.tests {
		for _, e := range rt.validate(c.resources) {
			errs = append(errs, fmt.Errorf("%s: %w", rt.source, e))
		}
		if slices.ContainsFunc(selected, func(r *Resource) bool { return r.Key() == rt.Spec.Resource }) {
			out = append(out, rt)
		}
	}
	return out, errors.Join(errs...)
}

// checkDir verifies that dir exists and is a directory.
func checkDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("descriptors directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("descriptors directory %q is not a directory", dir)
	}
	return nil
}

// readAll decodes every YAML file under dir. Hidden entries are skipped because Kubernetes
// mounts ConfigMaps through hidden "..data" directories that would duplicate every file.
// testdata directories hold fixtures, not descriptors.
func readAll(dir string) (*catalog, error) {
	c := &catalog{providers: map[string]*Provider{}, resources: map[string]*Resource{}}
	var errs []error
	walkErr := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		skip := path != dir && (strings.HasPrefix(name, ".") || (d.IsDir() && name == "testdata"))
		switch {
		case skip && d.IsDir():
			return filepath.SkipDir
		case skip, d.IsDir(), !isYAML(name):
			return nil
		}
		if err := c.add(path); err != nil {
			errs = append(errs, err)
		}
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("read descriptors: %w", walkErr)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	if len(c.resources) == 0 {
		return nil, fmt.Errorf("no resource descriptor found in %q", dir)
	}
	return c, nil
}

// isYAML reports whether a file name has a YAML extension.
func isYAML(name string) bool {
	ext := filepath.Ext(name)
	return ext == ".yaml" || ext == ".yml"
}

// add decodes one descriptor file and indexes it by kind and name.
func (c *catalog) add(path string) error {
	data, err := os.ReadFile(path) // #nosec G304 -- path comes from walking the operator-provided descriptor directory.
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if err := singleDocument(data); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	var h Header
	if err := yaml.Unmarshal(data, &h); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	switch h.Kind {
	case KindProvider:
		return c.addProvider(path, data)
	case KindResource:
		return c.addResource(path, data)
	case KindResourceTest:
		rt := &ResourceTest{source: path}
		if err := yaml.UnmarshalStrict(data, rt); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		c.tests = append(c.tests, rt)
		return nil
	}
	return fmt.Errorf("%s: unknown kind %q, want %s, %s or %s", path, h.Kind, KindProvider, KindResource, KindResourceTest)
}

// addProvider decodes a Provider strictly and rejects duplicate names.
func (c *catalog) addProvider(path string, data []byte) error {
	pv := &Provider{source: path}
	if err := yaml.UnmarshalStrict(data, pv); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if prev, dup := c.providers[pv.Metadata.Name]; dup {
		return fmt.Errorf("%s: provider %q already defined in %s", path, pv.Metadata.Name, prev.source)
	}
	c.providers[pv.Metadata.Name] = pv
	return nil
}

// addResource decodes a Resource strictly and rejects duplicate provider/name keys.
func (c *catalog) addResource(path string, data []byte) error {
	r := &Resource{source: path}
	if err := yaml.UnmarshalStrict(data, r); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	key := r.Spec.Provider + "/" + r.Metadata.Name
	if prev, dup := c.resources[key]; dup {
		return fmt.Errorf("%s: resource %q already defined in %s", path, key, prev.source)
	}
	c.resources[key] = r
	return nil
}

// singleDocument rejects multi-document files, which the YAML decoder would silently truncate.
func singleDocument(data []byte) error {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for first := true; sc.Scan(); first = false {
		line := strings.TrimRight(sc.Text(), " \t")
		if !first && (line == "---" || strings.HasPrefix(line, "--- ")) {
			return errors.New("only one YAML document per file is supported")
		}
	}
	return sc.Err()
}

// selectResources returns the enabled resources, or every resource sorted by key when enabled is empty.
func (c *catalog) selectResources(enabled []string) ([]*Resource, error) {
	keys := enabled
	if len(keys) == 0 {
		keys = slices.Sorted(maps.Keys(c.resources))
	}
	var errs []error
	out := make([]*Resource, 0, len(keys))
	for i, key := range keys {
		r, ok := c.resources[key]
		switch {
		case !ok:
			errs = append(errs, fmt.Errorf("enabled resource %q not found", key))
		case slices.Index(keys, key) != i:
			errs = append(errs, fmt.Errorf("enabled resource %q listed twice", key))
		default:
			out = append(out, r)
		}
	}
	return out, errors.Join(errs...)
}

// validateAll validates every provider first, because resources inherit their endpoint,
// then the selected resources and the uniqueness of the kinds they serve.
func validateAll(env *cel.Env, providers map[string]*Provider, resources []*Resource) error {
	var errs []error
	report := func(source string, probs problems) {
		for _, e := range probs {
			errs = append(errs, fmt.Errorf("%s: %w", source, e))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(providers)) {
		report(providers[name].source, providers[name].validate(env))
	}
	served := map[string]string{}
	for _, r := range resources {
		report(r.source, r.validate(env, providers))
		gk := r.Spec.CRD.Kind + "." + r.Spec.CRD.Group
		if prev, dup := served[gk]; dup {
			errs = append(errs, fmt.Errorf("%s: %s already served by %s", r.source, gk, prev))
		}
		served[gk] = r.source
	}
	return errors.Join(errs...)
}
