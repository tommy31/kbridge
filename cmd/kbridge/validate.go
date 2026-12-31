package main

import (
	"fmt"
	"io"
	"text/tabwriter"
)

// validate loads the descriptors and lists the resources they enable.
func validate(args []string, stdout, stderr io.Writer) error {
	fs, load := newFlagSet("validate", stderr)
	if err := parse(fs, args); err != nil {
		return err
	}
	set, err := load()
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	for _, r := range set.Resources {
		c := r.Spec.CRD
		_, _ = fmt.Fprintf(tw, "%s/%s\t%s.%s/%s\n", r.Spec.Provider, r.Metadata.Name, c.Kind, c.Group, c.Version)
	}
	_, _ = fmt.Fprintf(tw, "%d resource(s) valid\n", len(set.Resources))
	// Flush reports the write failures that the buffered rows ignore.
	return tw.Flush()
}
