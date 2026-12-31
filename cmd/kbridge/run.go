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
	"slices"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"kbridge/internal/controller"
	"kbridge/internal/discovery"
	"kbridge/internal/outbound"
)

// credentialsTTL bounds how long resolved credentials are reused before the Secret is read again.
const credentialsTTL = 5 * time.Minute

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
