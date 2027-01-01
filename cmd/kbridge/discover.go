package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"kbridge/internal/api"
	"kbridge/internal/discovery"
	"kbridge/internal/gen"
	"kbridge/internal/outbound"
)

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
