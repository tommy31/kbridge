package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"kbridge/internal/providertest"
)

// errTestsFailed reports failed test cases, already described on stdout.
var errTestsFailed = errors.New("test cases failed")

// test runs the ResourceTest cases of the enabled resources and prints one line per case.
func test(args []string, stdout, stderr io.Writer) error {
	fs, load := newFlagSet("test", stderr)
	pattern := fs.String("run", "", `regular expression selecting cases by "provider/resource: case name"`)
	if err := parse(fs, args); err != nil {
		return err
	}
	var filter *regexp.Regexp
	if *pattern != "" {
		var err error
		if filter, err = regexp.Compile(*pattern); err != nil {
			return fmt.Errorf("--run: %w", err)
		}
	}
	set, err := load()
	if err != nil {
		return err
	}
	failed := 0
	results := providertest.Run(context.Background(), set, filter)
	for _, r := range results {
		if r.Err == nil {
			_, _ = fmt.Fprintf(stdout, "ok    %s: %s\n", r.Resource, r.Case)
			continue
		}
		failed++
		_, _ = fmt.Fprintf(stdout, "FAIL  %s: %s\n      %s\n", r.Resource, r.Case, strings.ReplaceAll(r.Err.Error(), "\n", "\n      "))
	}
	_, _ = fmt.Fprintf(stdout, "%d case(s) passed, %d failed\n", len(results)-failed, failed)
	if failed > 0 {
		return errTestsFailed
	}
	return nil
}
