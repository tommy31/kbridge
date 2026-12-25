package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/duration"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"kbridge/internal/api"
)

// labelProvider marks the CRD of a managed resource kind with its provider; the ProviderConfig CRD has none.
const labelProvider = "kbridge.io/provider"

// resourcesTimeout bounds a whole listing, so that an unreachable cluster fails instead of hanging.
const resourcesTimeout = 30 * time.Second

// clusterFlags names the cluster that a listing command reads, as kubectl flags do.
type clusterFlags struct {
	kubeconfig string
	context    string
}

// bind registers the flags that name the cluster.
func (c *clusterFlags) bind(fs *flag.FlagSet) {
	fs.StringVar(&c.kubeconfig, "kubeconfig", "", "kubeconfig file; empty uses KUBECONFIG, then ~/.kube/config")
	fs.StringVar(&c.context, "context", "", "kubeconfig context; empty uses the current one")
}

// client returns a client of the cluster that the flags name.
func (c *clusterFlags) client() (client.Reader, error) {
	cfg, err := userConfig(c.kubeconfig, c.context)
	if err != nil {
		return nil, fmt.Errorf("kubernetes client configuration: %w", err)
	}
	scheme, err := newScheme()
	if err != nil {
		return nil, err
	}
	reader, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return nil, fmt.Errorf("kubernetes client: %w", err)
	}
	return reader, nil
}

// list prints the managed resources of a cluster, or its ProviderConfigs when the subject "providers" follows.
func list(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	switch {
	case len(args) > 0 && args[0] == "providers":
		return providerConfigs(ctx, args[1:], stdout, stderr)
	case len(args) > 0 && !strings.HasPrefix(args[0], "-"):
		return fmt.Errorf("unknown subject %q: \"kbridge list\" lists the managed resources, \"kbridge list providers\" the ProviderConfigs", args[0])
	}
	return resources(ctx, args, stdout, stderr)
}

// resourcesOptions holds the flags of "kbridge list".
type resourcesOptions struct {
	clusterFlags
	namespace string
	provider  string
}

// managedResource is one line of the listing.
type managedResource struct {
	Provider       string
	Kind           string
	Namespace      string
	Name           string
	ProviderConfig string
	Ready          string
	Synced         string
	ExternalName   string
	Created        time.Time
}

// parseResourcesFlags reads the flags of "kbridge list".
func parseResourcesFlags(args []string, stderr io.Writer) (resourcesOptions, error) {
	var o resourcesOptions
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	o.bind(fs)
	fs.StringVar(&o.namespace, "namespace", "", "namespace to list; empty lists every namespace")
	fs.StringVar(&o.provider, "provider", "", "provider to list, such as unifi; empty lists every provider")
	return o, parse(fs, args)
}

// resources prints the managed resources of the cluster that the kubeconfig names.
func resources(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	o, err := parseResourcesFlags(args, stderr)
	if err != nil {
		return err
	}
	c, err := o.client()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, resourcesTimeout)
	defer cancel()
	list, err := listManaged(ctx, c, o)
	if err != nil {
		return err
	}
	return printManaged(stdout, list, time.Now())
}

// userConfig loads the kubeconfig as kubectl does: this command runs on a workstation, not in the cluster.
func userConfig(kubeconfig, kubeContext string) (*rest.Config, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = kubeconfig
	overrides := &clientcmd.ConfigOverrides{CurrentContext: kubeContext}
	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, overrides).ClientConfig()
}

// listManaged lists the resources of every kind whose CRD kbridge generated, sorted for a stable output.
func listManaged(ctx context.Context, c client.Reader, o resourcesOptions) ([]managedResource, error) {
	selector := client.HasLabels{labelProvider}
	var crds apiextv1.CustomResourceDefinitionList
	if err := c.List(ctx, &crds, selector); err != nil {
		return nil, fmt.Errorf("listing the kbridge CRDs: %w", err)
	}
	if len(crds.Items) == 0 {
		return nil, errors.New("no kbridge CRD in the cluster: is kbridge installed, and is this the right context?")
	}
	var out []managedResource
	for _, crd := range crds.Items {
		provider := crd.Labels[labelProvider]
		if o.provider != "" && o.provider != provider {
			continue
		}
		items, err := listKind(ctx, c, servedKind(crd), o.namespace)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			out = append(out, describe(provider, item))
		}
	}
	slices.SortFunc(out, func(a, b managedResource) int {
		return strings.Compare(a.Provider+"/"+a.Kind+"/"+a.Namespace+"/"+a.Name, b.Provider+"/"+b.Kind+"/"+b.Namespace+"/"+b.Name)
	})
	return out, nil
}

// servedKind returns the list kind of the version of a CRD that the API server stores.
func servedKind(crd apiextv1.CustomResourceDefinition) schema.GroupVersionKind {
	version := ""
	for _, v := range crd.Spec.Versions {
		if v.Storage {
			version = v.Name
		}
	}
	return schema.GroupVersionKind{Group: crd.Spec.Group, Version: version, Kind: crd.Spec.Names.ListKind}
}

// listKind lists the resources of one kind, in one namespace or in all.
func listKind(ctx context.Context, c client.Reader, gvk schema.GroupVersionKind, namespace string) ([]unstructured.Unstructured, error) {
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(gvk)
	if err := c.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("listing %s.%s: %w", gvk.Kind, gvk.Group, err)
	}
	return list.Items, nil
}

// describe reads the columns of the listing from a managed resource.
func describe(provider string, u unstructured.Unstructured) managedResource {
	ref, _, _ := unstructured.NestedString(u.Object, "spec", "providerConfigRef")
	return managedResource{
		Provider:       provider,
		Kind:           u.GetKind(),
		Namespace:      u.GetNamespace(),
		Name:           u.GetName(),
		ProviderConfig: ref,
		Ready:          condition(u, "Ready"),
		Synced:         condition(u, "Synced"),
		ExternalName:   u.GetAnnotations()[api.AnnotationExternalName],
		Created:        u.GetCreationTimestamp().Time,
	}
}

// condition returns the status of a condition, with its reason when it is not True.
func condition(u unstructured.Unstructured, kind string) string {
	conditions, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	for _, raw := range conditions {
		c, ok := raw.(map[string]any)
		if !ok || c["type"] != kind {
			continue
		}
		status, _ := c["status"].(string)
		reason, _ := c["reason"].(string)
		if status == "True" || reason == "" {
			return status
		}
		return status + " (" + reason + ")"
	}
	return "-"
}

// printManaged writes the listing as a table, with the age of each resource at the given time.
func printManaged(w io.Writer, list []managedResource, now time.Time) error {
	if len(list) == 0 {
		_, err := fmt.Fprintln(w, "No managed resource found.")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	_, _ = fmt.Fprintln(tw, "PROVIDER\tKIND\tNAMESPACE\tNAME\tPROVIDERCONFIG\tREADY\tSYNCED\tEXTERNAL-NAME\tAGE")
	for _, r := range list {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			r.Provider, r.Kind, r.Namespace, r.Name, r.ProviderConfig, r.Ready, r.Synced, dash(r.ExternalName), duration.HumanDuration(now.Sub(r.Created)))
	}
	return tw.Flush()
}

// providersOptions holds the flags of "kbridge list providers".
type providersOptions struct {
	clusterFlags
	provider string
}

// providerConfig is one line of the providers listing.
type providerConfig struct {
	Name       string
	Provider   string
	Endpoint   string
	Namespaces string
	Discovery  string
	Discovered string
	Created    time.Time
}

// providerConfigs prints the ProviderConfigs of the cluster that the kubeconfig names.
func providerConfigs(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	var o providersOptions
	fs := flag.NewFlagSet("list providers", flag.ContinueOnError)
	fs.SetOutput(stderr)
	o.bind(fs)
	fs.StringVar(&o.provider, "provider", "", "provider to list, such as unifi; empty lists every provider")
	if err := parse(fs, args); err != nil {
		return err
	}
	c, err := o.client()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, resourcesTimeout)
	defer cancel()
	list, err := listProviderConfigs(ctx, c, o.provider)
	if err != nil {
		return err
	}
	return printProviderConfigs(stdout, list, time.Now())
}

// listProviderConfigs lists the ProviderConfigs, of one provider or of all, sorted by name.
func listProviderConfigs(ctx context.Context, c client.Reader, provider string) ([]providerConfig, error) {
	gvk := api.ProviderConfigGVK
	gvk.Kind += "List"
	items, err := listKind(ctx, c, gvk, "")
	if err != nil {
		return nil, err
	}
	var out []providerConfig
	for _, item := range items {
		var spec api.ProviderConfigSpec
		raw, _, _ := unstructured.NestedMap(item.Object, "spec")
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &spec); err != nil {
			return nil, fmt.Errorf("ProviderConfig %s: %w", item.GetName(), err)
		}
		if provider != "" && provider != spec.Provider {
			continue
		}
		pc := providerConfig{
			Name: item.GetName(), Provider: spec.Provider, Endpoint: spec.Endpoint,
			Namespaces: strings.Join(spec.AllowedNamespaces, ","),
			Discovered: condition(item, api.ConditionDiscovered), Created: item.GetCreationTimestamp().Time,
		}
		if spec.Discovery != nil {
			pc.Discovery = spec.Discovery.Mode
		}
		out = append(out, pc)
	}
	slices.SortFunc(out, func(a, b providerConfig) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// printProviderConfigs writes the listing as a table, with the age of each ProviderConfig at the given time.
func printProviderConfigs(w io.Writer, list []providerConfig, now time.Time) error {
	if len(list) == 0 {
		_, err := fmt.Fprintln(w, "No ProviderConfig found.")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	_, _ = fmt.Fprintln(tw, "NAME\tPROVIDER\tENDPOINT\tNAMESPACES\tDISCOVERY\tDISCOVERED\tAGE")
	for _, p := range list {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			p.Name, p.Provider, dash(p.Endpoint), dash(p.Namespaces), dash(p.Discovery), p.Discovered, duration.HumanDuration(now.Sub(p.Created)))
	}
	return tw.Flush()
}

// dash shows an empty column as a dash, as kubectl does.
func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
