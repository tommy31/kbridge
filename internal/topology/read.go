// Package topology draws the map of a cluster: what serves each address, what each workload needs, and where it all runs.
// It links the objects of Kubernetes with the ones that kbridge manages, and traces each outage back to its cause.
// It never reads a Secret, and it returns no environment variable: it only looks in them for the names of Services.
package topology

import (
	"context"
	"fmt"
	"sync"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// parallelLists bounds the kinds listed at once, to spare the API server.
const parallelLists = 4

// The kinds below come from products that a cluster may not run.
var (
	middlewareGVK = schema.GroupVersionKind{Group: "traefik.io", Version: "v1alpha1", Kind: "MiddlewareList"}
	volumeGVK     = schema.GroupVersionKind{Group: "longhorn.io", Version: "v1beta2", Kind: "VolumeList"}
	replicaGVK    = schema.GroupVersionKind{Group: "longhorn.io", Version: "v1beta2", Kind: "ReplicaList"}
)

// Cluster is what the map is drawn from.
type Cluster struct {
	Nodes        corev1.NodeList
	Pods         corev1.PodList
	Services     corev1.ServiceList
	Slices       discoveryv1.EndpointSliceList
	Volumes      corev1.PersistentVolumeList
	Claims       corev1.PersistentVolumeClaimList
	Deployments  appsv1.DeploymentList
	StatefulSets appsv1.StatefulSetList
	DaemonSets   appsv1.DaemonSetList
	Ingresses    networkingv1.IngressList
	Middlewares  unstructured.UnstructuredList
	Longhorn     unstructured.UnstructuredList
	Replicas     unstructured.UnstructuredList
	// Providers and Managed come from the inventory of kbridge.
	Providers []Provider
	Managed   []Managed
	// Unread names the kinds that could not be read: what they would tell is unknown, not broken.
	Unread map[string]bool
}

// Provider is one ProviderConfig.
type Provider struct {
	Name     string
	Provider string
	Endpoint string
	// DisplayName names the device behind the endpoint, instead of the ProviderConfig.
	DisplayName string
}

// Managed is one resource that kbridge manages.
type Managed struct {
	Ref            Ref
	ProviderConfig string
	ExternalName   string
	// State is one of the states of a sync, or nothing when all is well.
	State string
	// Failing reports that the last sync failed, for the reason in Message, and Unreachable that the API did not answer.
	Failing     bool
	Unreachable bool
	Message     string
	Observed    map[string]any
	// DependsOn is the annotation that lists what the resource needs.
	DependsOn string
}

// list is one kind to read, under the name that its permission has.
type list struct {
	name string
	into client.ObjectList
}

// lists returns what the map reads. deploy/ui-map/rbac.yaml allows the same kinds.
func (c *Cluster) lists() []list {
	c.Middlewares.SetGroupVersionKind(middlewareGVK)
	c.Longhorn.SetGroupVersionKind(volumeGVK)
	c.Replicas.SetGroupVersionKind(replicaGVK)
	return []list{
		{"nodes", &c.Nodes}, {"pods", &c.Pods}, {"services", &c.Services}, {"endpointslices.discovery.k8s.io", &c.Slices},
		{"persistentvolumes", &c.Volumes}, {"persistentvolumeclaims", &c.Claims},
		{"deployments.apps", &c.Deployments}, {"statefulsets.apps", &c.StatefulSets}, {"daemonsets.apps", &c.DaemonSets},
		{"ingresses.networking.k8s.io", &c.Ingresses}, {"middlewares.traefik.io", &c.Middlewares},
		{"volumes.longhorn.io", &c.Longhorn}, {"replicas.longhorn.io", &c.Replicas},
	}
}

// Read lists the objects of the cluster. A kind that cannot be read is reported and leaves the others on the map;
// one that the cluster does not serve is only absent.
func Read(ctx context.Context, c client.Reader) (*Cluster, []string) {
	cluster := &Cluster{Unread: map[string]bool{}}
	lists := cluster.lists()
	failed := make([]error, len(lists))
	slots := make(chan struct{}, parallelLists)
	var wg sync.WaitGroup
	for i, l := range lists {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			failed[i] = c.List(ctx, l.into)
		})
	}
	wg.Wait()
	problems := []string{}
	for i, err := range failed {
		if err != nil && !meta.IsNoMatchError(err) {
			cluster.Unread[lists[i].name] = true
			problems = append(problems, fmt.Sprintf("map: listing %s: %v", lists[i].name, err))
		}
	}
	return cluster, problems
}
