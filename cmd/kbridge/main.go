// Command kbridge reconciles Kubernetes custom resources with external HTTP APIs
// described by YAML descriptors.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/go-logr/logr"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"kbridge/internal/controller"
	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
	"kbridge/internal/gen"
	"kbridge/internal/providertest"
)

const usage = `usage: kbridge <command> [flags]

commands:
  validate   load and validate descriptors, then list the enabled resources
  test       run the ResourceTest cases of the enabled resources
  gen        print the CRDs and RBAC the enabled resources need
  run        run the controllers
`

// credentialsTTL bounds how long resolved credentials are reused before the Secret is read again.
const credentialsTTL = 5 * time.Minute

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

// descriptorFlags registers the flags that select descriptors and returns their loader.
func descriptorFlags(fs *flag.FlagSet) func() (*descriptor.Set, error) {
	dir := fs.String("descriptors", "", "directory holding Provider and Resource descriptors (required)")
	resources := fs.String("resources", "", "comma-separated provider/resource list to enable; empty enables all")
	return func() (*descriptor.Set, error) {
		if *dir == "" {
			return nil, errors.New("--descriptors is required")
		}
		return descriptor.Load(*dir, splitList(*resources))
	}
}

// parse parses args and rejects positional arguments, which usually come from a list
// separated by spaces instead of commas.
func parse(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments %q; separate list items with commas", fs.Args())
	}
	return nil
}

// validate loads the descriptors and lists the resources they enable.
func validate(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	load := descriptorFlags(fs)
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
	// The tabwriter buffers rows, so Flush reports any write failure.
	_, _ = fmt.Fprintf(tw, "%d resource(s) valid\n", len(set.Resources))
	return tw.Flush()
}

// errTestsFailed reports failed test cases, already described on stdout.
var errTestsFailed = errors.New("test cases failed")

// test runs the ResourceTest cases of the enabled resources and prints one line per case.
func test(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(stderr)
	load := descriptorFlags(fs)
	pattern := fs.String("run", "", `Regular expression selecting cases by "provider/resource: case name".`)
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

// generate prints the CRDs and RBAC the enabled resources need.
func generate(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("gen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	load := descriptorFlags(fs)
	namespace := fs.String("namespace", "kbridge", "namespace the controller runs in")
	serviceAccount := fs.String("service-account", "kbridge", "service account the controller runs as")
	if err := parse(fs, args); err != nil {
		return err
	}
	set, err := load()
	if err != nil {
		return err
	}
	objs, err := gen.Manifests(set, gen.Options{Namespace: *namespace, ServiceAccount: *serviceAccount})
	if err != nil {
		return err
	}
	return gen.Write(stdout, objs)
}

// runOptions holds the flags of the run command.
type runOptions struct {
	namespace   string
	kubeconfig  string
	metricsAddr string
	healthAddr  string
	leaderElect bool
	workers     int
	level       slog.Level
}

// parseRunFlags parses the run flags and returns them with the descriptor loader.
func parseRunFlags(args []string, stderr io.Writer) (runOptions, func() (*descriptor.Set, error), error) {
	var o runOptions
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	load := descriptorFlags(fs)
	fs.StringVar(&o.namespace, "namespace", "", "namespace holding the credential Secrets and the leader election lease (required)")
	fs.StringVar(&o.kubeconfig, "kubeconfig", "", "kubeconfig file; empty uses the in-cluster service account")
	fs.StringVar(&o.metricsAddr, "metrics-addr", ":8080", `metrics listen address; "0" disables it`)
	fs.StringVar(&o.healthAddr, "health-addr", ":8081", `health probe listen address; "0" disables it`)
	fs.BoolVar(&o.leaderElect, "leader-elect", true, "elect a leader so that only one replica reconciles")
	fs.IntVar(&o.workers, "workers", 4, "concurrent reconciles per resource kind")
	fs.TextVar(&o.level, "log-level", slog.LevelInfo, "log level: debug, info, warn or error")
	if err := parse(fs, args); err != nil {
		return o, nil, err
	}
	if o.namespace == "" {
		return o, nil, errors.New("--namespace is required")
	}
	if o.workers < 1 {
		return o, nil, errors.New("--workers must be at least 1")
	}
	return o, load, nil
}

// levelName writes every level below info as DEBUG. logr verbosity levels, used by kbridge
// and controller-runtime, map to the slog levels in between, which slog writes as DEBUG+1 and so on.
func levelName(groups []string, a slog.Attr) slog.Attr {
	if level, ok := a.Value.Any().(slog.Level); ok && len(groups) == 0 && a.Key == slog.LevelKey && level < slog.LevelInfo {
		a.Value = slog.StringValue(slog.LevelDebug.String())
	}
	return a
}

// serve runs the controllers of the enabled resources until ctx is cancelled.
func serve(ctx context.Context, args []string, stderr io.Writer) error {
	o, load, err := parseRunFlags(args, stderr)
	if err != nil {
		return err
	}
	set, err := load()
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: o.level, ReplaceAttr: levelName}))
	slog.SetDefault(logger)
	ctrl.SetLogger(logr.FromSlogHandler(logger.Handler()))
	cfg, err := restConfig(o.kubeconfig)
	if err != nil {
		return fmt.Errorf("kubernetes client configuration: %w", err)
	}
	scheme := runtime.NewScheme()
	if err := errors.Join(clientgoscheme.AddToScheme(scheme), apiextv1.AddToScheme(scheme)); err != nil {
		return err
	}
	// The check runs before the manager exists, because the manager opens its listeners.
	reader, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return fmt.Errorf("create client: %w", err)
	}
	if err := controller.CheckCRDs(ctx, reader, set); err != nil {
		return err
	}
	mgr, err := newManager(cfg, scheme, o)
	if err != nil {
		return err
	}
	opts := controller.Options{Namespace: o.namespace, Workers: o.workers, Transport: engine.DefaultTransport(), CredentialsTTL: credentialsTTL}
	if err := controller.Setup(mgr, set, opts); err != nil {
		return err
	}
	logger.InfoContext(ctx, "starting controllers", "resources", len(set.Resources), "namespace", o.namespace)
	return mgr.Start(ctx)
}

// restConfig loads the kubeconfig file when one is given, the in-cluster configuration
// otherwise; it never reads a kubeconfig the operator did not name.
func restConfig(kubeconfig string) (*rest.Config, error) {
	if kubeconfig != "" {
		return clientcmd.BuildConfigFromFlags("", kubeconfig)
	}
	return rest.InClusterConfig()
}

// newManager builds a manager that caches managed resources as unstructured objects.
func newManager(cfg *rest.Config, scheme *runtime.Scheme, o runOptions) (ctrl.Manager, error) {
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:                        scheme,
		Metrics:                       metricsserver.Options{BindAddress: o.metricsAddr},
		HealthProbeBindAddress:        o.healthAddr,
		LeaderElection:                o.leaderElect,
		LeaderElectionID:              "kbridge",
		LeaderElectionNamespace:       o.namespace,
		LeaderElectionReleaseOnCancel: true,
		Client:                        client.Options{Cache: &client.CacheOptions{Unstructured: true}},
	})
	if err != nil {
		return nil, fmt.Errorf("create manager: %w", err)
	}
	if err := errors.Join(mgr.AddHealthzCheck("ping", healthz.Ping), mgr.AddReadyzCheck("ping", healthz.Ping)); err != nil {
		return nil, err
	}
	return mgr, nil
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
