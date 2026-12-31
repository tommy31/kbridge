// Command kbridge reconciles Kubernetes custom resources with the HTTP APIs that YAML descriptors describe.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"kbridge/internal/api"
	"kbridge/internal/controller"
	"kbridge/internal/descriptor"
	"kbridge/internal/discovery"
	"kbridge/internal/gen"
	"kbridge/internal/outbound"
	"kbridge/internal/providertest"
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

// generate prints the CRDs and RBAC the enabled resources need.
func generate(args []string, stdout, stderr io.Writer) error {
	fs, load := newFlagSet("gen", stderr)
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
	pprofAddr   string
	leaderElect bool
	workers     int
	level       slog.Level
	// selection repeats the descriptor flags, for the discovery workloads to load the same descriptors.
	selection []string
}

// selectionArgs returns the descriptor flags that were set, in a form a child process takes.
func selectionArgs(fs *flag.FlagSet) []string {
	var out []string
	for _, name := range []string{"descriptors", "resources"} {
		if v := fs.Lookup(name).Value.String(); v != "" {
			out = append(out, "--"+name+"="+v)
		}
	}
	return out
}

// parseRunFlags parses the run flags and returns them with the descriptor loader.
func parseRunFlags(args []string, stderr io.Writer) (runOptions, loader, error) {
	var o runOptions
	fs, load := newFlagSet("run", stderr)
	fs.StringVar(&o.namespace, "namespace", "", "namespace holding the credential Secrets and the leader election lease (required)")
	fs.StringVar(&o.kubeconfig, "kubeconfig", "", "kubeconfig file; empty uses the in-cluster service account")
	fs.StringVar(&o.metricsAddr, "metrics-addr", ":8080", `metrics listen address; "0" disables it`)
	fs.StringVar(&o.healthAddr, "health-addr", ":8081", `health probe listen address; "0" disables it`)
	fs.StringVar(&o.pprofAddr, "pprof-addr", "", "pprof listen address on the loopback interface, such as 127.0.0.1:6060; empty disables it")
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
	if err := validatePprofAddr(o.pprofAddr); err != nil {
		return o, nil, err
	}
	o.selection = selectionArgs(fs)
	return o, load, nil
}

// validatePprofAddr accepts an empty address, which disables pprof, or a loopback host with a port from 1 to 65535.
func validatePprofAddr(addr string) error {
	if addr == "" {
		return nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("--pprof-addr %q must be host:port, such as 127.0.0.1:6060: %w", addr, err)
	}
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("--pprof-addr %q must be a loopback address, because pprof exposes process internals", addr)
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return fmt.Errorf("--pprof-addr %q has a port that is not between 1 and 65535", addr)
	}
	return nil
}

// setupLogging writes JSON logs on stderr for the process and controller-runtime.
func setupLogging(stderr io.Writer, level slog.Level) *slog.Logger {
	logger := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: level, ReplaceAttr: levelName}))
	slog.SetDefault(logger)
	ctrl.SetLogger(logr.FromSlogHandler(logger.Handler()))
	return logger
}

// newScheme returns the scheme of the core, apps, batch and CRD types.
func newScheme() (*runtime.Scheme, error) {
	scheme := runtime.NewScheme()
	if err := errors.Join(clientgoscheme.AddToScheme(scheme), apiextv1.AddToScheme(scheme)); err != nil {
		return nil, err
	}
	return scheme, nil
}

// levelName logs every logr verbosity level as DEBUG, which slog would otherwise write as DEBUG+3 and the like.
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
	logger := setupLogging(stderr, o.level)
	cfg, err := restConfig(o.kubeconfig)
	if err != nil {
		return fmt.Errorf("kubernetes client configuration: %w", err)
	}
	scheme, err := newScheme()
	if err != nil {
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
	opts := controller.Options{
		Namespace: o.namespace, Workers: o.workers, CredentialsTTL: credentialsTTL,
		Transport: outbound.DefaultTransport(), InsecureTransport: outbound.InsecureTransport(),
	}
	workloads := discovery.WorkloadSetup{Namespace: o.namespace}
	if discovery.Enabled(set) {
		workloads.Options, err = ownWorkload(ctx, reader, o.namespace, os.Getenv("POD_NAME"), o.selection)
		if err != nil {
			// The controllers still run, as outside a cluster; a ProviderConfig that sets spec.discovery reports the error in its status.
			logger.WarnContext(ctx, "discovery workloads unavailable", "error", err.Error())
			workloads.Options, workloads.Unavailable = nil, err
		}
	}
	if err := controller.Setup(mgr, set, opts); err != nil {
		return err
	}
	if err := discovery.SetupWorkloads(mgr, set, workloads); err != nil {
		return err
	}
	logger.InfoContext(ctx, "starting controllers", "resources", len(set.Resources), "namespace", o.namespace)
	return mgr.Start(ctx)
}

// ownWorkload copies the image, identity and security settings of the controller pod for the discovery workloads.
func ownWorkload(ctx context.Context, reader client.Reader, namespace, podName string, selection []string) (*discovery.WorkloadOptions, error) {
	if podName == "" {
		return nil, errors.New("POD_NAME is not set; the deployment passes it from metadata.name")
	}
	var pod corev1.Pod
	if err := reader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: podName}, &pod); err != nil {
		return nil, fmt.Errorf("read own pod %s/%s: %w", namespace, podName, err)
	}
	if len(pod.Spec.Containers) == 0 {
		return nil, fmt.Errorf("pod %s/%s has no container", namespace, podName)
	}
	c := pod.Spec.Containers[0]
	if i := slices.IndexFunc(pod.Spec.Containers, func(c corev1.Container) bool { return c.Name == "kbridge" }); i >= 0 {
		c = pod.Spec.Containers[i]
	}
	volumes, mounts := mountedVolumes(pod.Spec.Volumes, c.VolumeMounts)
	return &discovery.WorkloadOptions{
		Image: c.Image, ImagePullPolicy: c.ImagePullPolicy, ImagePullSecrets: pod.Spec.ImagePullSecrets,
		ServiceAccount: pod.Spec.ServiceAccountName, PodSecurityContext: pod.Spec.SecurityContext,
		SecurityContext: c.SecurityContext, Args: selection,
		Env: c.Env, EnvFrom: c.EnvFrom, Volumes: volumes, VolumeMounts: mounts,
		NodeSelector: pod.Spec.NodeSelector, Tolerations: pod.Spec.Tolerations, Affinity: pod.Spec.Affinity,
		PriorityClassName: pod.Spec.PriorityClassName,
	}, nil
}

// serviceAccountVolume prefixes the token volume that Kubernetes adds to every pod, under a name of its own each time.
const serviceAccountVolume = "kube-api-access-"

// mountedVolumes keeps the volumes that the controller container mounts: the volumes of the other containers are not for discovery,
// and Kubernetes gives the discovery pod its own service account token.
func mountedVolumes(volumes []corev1.Volume, mounts []corev1.VolumeMount) ([]corev1.Volume, []corev1.VolumeMount) {
	var keptMounts []corev1.VolumeMount
	for _, m := range mounts {
		if !strings.HasPrefix(m.Name, serviceAccountVolume) {
			keptMounts = append(keptMounts, m)
		}
	}
	var keptVolumes []corev1.Volume
	for _, v := range volumes {
		if slices.ContainsFunc(keptMounts, func(m corev1.VolumeMount) bool { return m.Name == v.Name }) {
			keptVolumes = append(keptVolumes, v)
		}
	}
	return keptVolumes, keptMounts
}

// discoverOptions holds the flags of the discover command.
type discoverOptions struct {
	discovery.DiscoverOptions
	kubeconfig string
	watch      bool
	level      slog.Level
}

// parseDiscoverFlags parses the discover flags and returns them with the descriptor loader.
func parseDiscoverFlags(args []string, stderr io.Writer) (discoverOptions, loader, error) {
	var o discoverOptions
	fs, load := newFlagSet("discover", stderr)
	fs.StringVar(&o.Namespace, "namespace", "", "namespace holding the credential Secrets (required)")
	fs.StringVar(&o.ProviderConfig, "provider-config", "", "ProviderConfig whose external objects are discovered (required)")
	fs.StringVar(&o.TargetNamespace, "target-namespace", "", "namespace of the managed resources; empty uses spec.discovery.namespace of the ProviderConfig")
	fs.BoolVar(&o.Apply, "apply", false, "create the managed resources; without it, print them as YAML")
	fs.BoolVar(&o.watch, "watch", false, "run a pass at every spec.discovery.interval until stopped; needs --apply")
	fs.StringVar(&o.kubeconfig, "kubeconfig", "", "kubeconfig file; empty uses the in-cluster service account")
	fs.TextVar(&o.level, "log-level", slog.LevelInfo, "log level: debug, info, warn or error")
	if err := parse(fs, args); err != nil {
		return o, nil, err
	}
	switch {
	case o.Namespace == "":
		return o, nil, errors.New("--namespace is required")
	case o.ProviderConfig == "":
		return o, nil, errors.New("--provider-config is required")
	case o.watch && !o.Apply:
		return o, nil, errors.New("--watch needs --apply")
	}
	return o, load, nil
}

// errDiscoveryIncomplete reports a pass that left external objects without a managed resource, already logged one by one.
var errDiscoveryIncomplete = errors.New("discovery left some external objects without a managed resource")

// discover runs discovery passes over one ProviderConfig: once, or at every interval with --watch.
func discover(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	o, load, err := parseDiscoverFlags(args, stderr)
	if err != nil {
		return err
	}
	set, err := load()
	if err != nil {
		return err
	}
	logger := setupLogging(stderr, o.level)
	cfg, err := restConfig(o.kubeconfig)
	if err != nil {
		return fmt.Errorf("kubernetes client configuration: %w", err)
	}
	scheme, err := newScheme()
	if err != nil {
		return err
	}
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return fmt.Errorf("create client: %w", err)
	}
	o.Transport, o.InsecureTransport = outbound.DefaultTransport(), outbound.InsecureTransport()
	d, err := discovery.NewDiscoverer(c, set, o.DiscoverOptions)
	if err != nil {
		return err
	}
	for {
		res, err := d.Pass(ctx)
		if err == nil {
			err = report(ctx, logger, stdout, o, res)
		}
		if !o.watch {
			return err
		}
		if err != nil {
			logger.ErrorContext(ctx, "discovery pass failed", "error", err.Error())
		}
		interval := res.Interval
		if interval == 0 {
			interval = api.DefaultDiscoveryInterval
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

// report prints the resources of a dry pass, or logs what an applied pass did; a pass with failures returns an error.
func report(ctx context.Context, logger *slog.Logger, stdout io.Writer, o discoverOptions, res discovery.Result) error {
	for _, err := range res.Errors {
		logger.ErrorContext(ctx, "external object not taken over", "error", err.Error())
	}
	if !o.Apply {
		objs := make([]runtime.Object, len(res.Objects))
		for i, obj := range res.Objects {
			objs[i] = obj
		}
		if err := gen.Write(stdout, objs); err != nil {
			return err
		}
	}
	logger.InfoContext(ctx, "discovery pass", "providerConfig", o.ProviderConfig, "applied", o.Apply,
		"new", len(res.Objects), "alreadyManaged", res.Managed, "excluded", res.Excluded, "failed", len(res.Errors))
	if len(res.Errors) > 0 {
		return errDiscoveryIncomplete
	}
	return nil
}

// restConfig never reads a kubeconfig the operator did not name: without one, only the in-cluster configuration applies.
// The client-side rate limit is off, because its default of 5 requests per second for each kind caps the
// reconciliations far below what the providers allow: API Priority and Fairness paces the requests on the server.
func restConfig(kubeconfig string) (*rest.Config, error) {
	cfg, err := loadRestConfig(kubeconfig)
	if err != nil {
		return nil, err
	}
	cfg.QPS = -1
	return cfg, nil
}

// loadRestConfig reads the kubeconfig the operator named, or the in-cluster configuration without one.
func loadRestConfig(kubeconfig string) (*rest.Config, error) {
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
		PprofBindAddress:              o.pprofAddr,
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
