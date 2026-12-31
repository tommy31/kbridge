// Command kbridge reconciles Kubernetes custom resources with the HTTP APIs that YAML descriptors describe.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	ctrl "sigs.k8s.io/controller-runtime"
)

const usage = `usage: kbridge <command> [flags]

commands:
  validate   load and validate descriptors, then list the enabled resources
  test       run the ResourceTest cases of the enabled resources
  gen        print the CRDs and RBAC the enabled resources need
  run        run the controllers
  discover   create a managed resource for each external object of a ProviderConfig that has none
  list       list the managed resources of a cluster, or its ProviderConfigs with "list providers"
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run dispatches the subcommand and returns the process exit code.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "validate":
		err = validate(args[1:], stdout, stderr)
	case "test":
		err = test(args[1:], stdout, stderr)
	case "gen":
		err = generate(args[1:], stdout, stderr)
	case "run":
		err = serve(ctrl.SetupSignalHandler(), args[1:], stderr)
	case "discover":
		err = discover(ctrl.SetupSignalHandler(), args[1:], stdout, stderr)
	case "list":
		err = list(ctrl.SetupSignalHandler(), args[1:], stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	switch {
	case errors.Is(err, flag.ErrHelp):
		return 0
	case err != nil:
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}
