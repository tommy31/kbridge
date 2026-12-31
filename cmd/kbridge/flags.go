package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"kbridge/internal/descriptor"
)

// loader loads the descriptors that the flags of a command select.
type loader func() (*descriptor.Set, error)

// newFlagSet returns the flag set of a command, with the flags that select descriptors, and their loader.
func newFlagSet(name string, stderr io.Writer) (*flag.FlagSet, loader) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("descriptors", "", "directory holding Provider and Resource descriptors (required)")
	resources := fs.String("resources", "", "comma-separated provider/resource list to enable; empty enables all")
	return fs, func() (*descriptor.Set, error) {
		if *dir == "" {
			return nil, errors.New("--descriptors is required")
		}
		return descriptor.Load(*dir, splitList(*resources))
	}
}

// parse rejects positional arguments, which usually come from a list separated by spaces.
func parse(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments %q; separate list items with commas", fs.Args())
	}
	return nil
}

// splitList splits a comma-separated flag value and drops blank items.
func splitList(s string) []string {
	var out []string
	for _, item := range strings.Split(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}
