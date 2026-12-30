package topology

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"kbridge/internal/api"
)

const (
	cloud   = "Route/traefik/cloud.example.com"
	nasPage = "Route/traefik/nas.example.com"
	app     = "Deployment/web/cloud"
	db      = "StatefulSet/web/db"
	login   = "Deployment/auth/login"
	proxy   = "Deployment/edge/traefik"
	nas     = "Device//192.0.2.5"
	pool    = "Resource/infra/Dataset.storage/pool"
)

func object(namespace, name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Namespace: namespace, Name: name}
}

// template returns the pods of an application, with the variables given as name and value.
func template(name string, env ...string) corev1.PodTemplateSpec {
	c := corev1.Container{Name: name}
	for i := 0; i < len(env); i += 2 {
		c.Env = append(c.Env, corev1.EnvVar{Name: env[i], Value: env[i+1]})
	}
	return corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": name}}, Spec: corev1.PodSpec{Containers: []corev1.Container{c}}}
}

func deployment(namespace, name string, env ...string) appsv1.Deployment {
	return appsv1.Deployment{ObjectMeta: object(namespace, name), Spec: appsv1.DeploymentSpec{Template: template(name, env...)}, Status: appsv1.DeploymentStatus{ReadyReplicas: 1}}
}

func service(namespace, name, target string) corev1.Service {
	s := corev1.Service{ObjectMeta: object(namespace, name)}
	if target != "" {
		s.Spec.Selector = map[string]string{"app": target}
	}
	return s
}

func pod(namespace, name, node, ownerKind, owner string) corev1.Pod {
	return corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Labels: map[string]string{"pod-template-hash": "abc"}, OwnerReferences: []metav1.OwnerReference{{Kind: ownerKind, Name: owner}}},
		Spec:       corev1.PodSpec{NodeName: node},
		Status:     corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
	}
}

func ingress(name, host, backend, middlewares string) networkingv1.Ingress {
	class := "traefik"
	return networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Namespace: "web", Name: name, Annotations: map[string]string{"traefik.ingress.kubernetes.io/router.middlewares": middlewares}},
		Spec: networkingv1.IngressSpec{IngressClassName: &class, Rules: []networkingv1.IngressRule{{Host: host, IngressRuleValue: networkingv1.IngressRuleValue{
			HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{{Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: backend}}}}},
		}}}},
	}
}

func node(name string) corev1.Node {
	return corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name}, Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}}}
}

func vm(name, host string) Managed {
	return Managed{Ref: Ref{Group: "compute", Kind: "VirtualMachine", Namespace: "infra", Name: name}, ProviderConfig: "pve", Observed: map[string]any{"name": strings.ToUpper(name), "node": host, "state": "running", "cores": 4, "memory": 8192}}
}

func dataset(name, external string) Managed {
	return Managed{Ref: Ref{Group: "storage", Kind: "Dataset", Namespace: "infra", Name: name}, ProviderConfig: "nas", ExternalName: external}
}

func custom(namespace, name string, fields map[string]any) unstructured.Unstructured {
	u := unstructured.Unstructured{Object: fields}
	u.SetNamespace(namespace)
	u.SetName(name)
	return u
}

// sample is a cluster of three nodes on two hosts: an application behind a proxy and a login, its database on Longhorn,
// its files on a NAS, and the page of the NAS itself.
func sample() *Cluster {
	c := &Cluster{Unread: map[string]bool{}}
	c.Nodes.Items = []corev1.Node{node("a1"), node("a2"), node("b1")}
	c.Managed = []Managed{vm("a1", "alpha"), vm("a2", "alpha"), vm("b1", "beta"), dataset("pool", "pool")}
	c.Providers = []Provider{{Name: "pve", Provider: "proxmox", Endpoint: "https://nas.example.com/api"}, {Name: "nas", Provider: "truenas", Endpoint: "https://192.0.2.5/api"}, {Name: "spare", Provider: "aws", Endpoint: ""}}

	front := deployment("web", "cloud", "DB_HOST", "db", "DB_NAME", "cache", "SMTP", "smtp://mail.other.svc:25", "CACHE_URL", "redis://cache:6379")
	front.Annotations = map[string]string{"argocd.argoproj.io/tracking-id": "cloud:apps/Deployment:web/cloud", api.AnnotationDependsOn: "auth/login, absent"}
	front.Spec.Template.Spec.Volumes = []corev1.Volume{
		{VolumeSource: corev1.VolumeSource{NFS: &corev1.NFSVolumeSource{Server: "192.0.2.5", Path: "/mnt/pool/cloud/"}}},
	}
	traefik := deployment("edge", "traefik")
	traefik.Spec.Template.Spec.Containers[0].Args = []string{"--providers.kubernetesingress.ingressclass=traefik"}
	c.Deployments.Items = []appsv1.Deployment{front, deployment("web", "cache"), deployment("auth", "login"), traefik}
	c.StatefulSets.Items = []appsv1.StatefulSet{{ObjectMeta: object("web", "db"), Spec: appsv1.StatefulSetSpec{Template: template("db")}, Status: appsv1.StatefulSetStatus{ReadyReplicas: 1}}}
	database := pod("web", "db-0", "b1", "StatefulSet", "db")
	database.Spec.Volumes = []corev1.Volume{{VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "data-db-0"}}}}
	c.Pods.Items = []corev1.Pod{
		pod("web", "cloud-1", "a1", "ReplicaSet", "cloud-abc"), pod("web", "cache-1", "a1", "ReplicaSet", "cache-abc"),
		pod("auth", "login-1", "a2", "ReplicaSet", "login-abc"), pod("edge", "traefik-1", "b1", "ReplicaSet", "traefik-abc"), database,
	}
	c.Claims.Items = []corev1.PersistentVolumeClaim{{
		ObjectMeta: object("web", "data-db-0"), Spec: corev1.PersistentVolumeClaimSpec{VolumeName: "pv-db"},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound, Capacity: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("5Gi")}},
	}}
	c.Volumes.Items = []corev1.PersistentVolume{{ObjectMeta: object("", "pv-db"), Spec: corev1.PersistentVolumeSpec{PersistentVolumeSource: corev1.PersistentVolumeSource{
		CSI: &corev1.CSIPersistentVolumeSource{Driver: "driver.longhorn.io", VolumeHandle: "lh-db"},
	}}}}
	c.Longhorn.Items = []unstructured.Unstructured{custom("longhorn-system", "lh-db", map[string]any{"status": map[string]any{"robustness": "healthy"}})}
	for _, n := range []string{"a1", "b1"} {
		c.Replicas.Items = append(c.Replicas.Items, custom("longhorn-system", "lh-db-"+n, map[string]any{"spec": map[string]any{"volumeName": "lh-db", "nodeID": n}}))
	}
	c.Services.Items = []corev1.Service{
		service("web", "cloud", "cloud"), service("web", "cache", "cache"), service("web", "db", "db"), service("auth", "login", "login"),
		service("web", "nas", ""), service("default", "kubernetes", ""),
	}
	c.Slices.Items = []discoveryv1.EndpointSlice{{
		ObjectMeta: metav1.ObjectMeta{Namespace: "web", Name: "nas-1", Labels: map[string]string{discoveryv1.LabelServiceName: "nas"}},
		Endpoints:  []discoveryv1.Endpoint{{Addresses: []string{"192.0.2.5"}}},
	}}
	c.Middlewares.Items = []unstructured.Unstructured{
		custom("auth", "login", map[string]any{"spec": map[string]any{"forwardAuth": map[string]any{"address": "http://login.auth.svc.cluster.local:9000/x"}}}),
		custom("auth", "filter", map[string]any{"spec": map[string]any{"plugin": map[string]any{"p": map[string]any{"host": "cache.web.svc:80", "on": true}}}}),
	}
	c.Ingresses.Items = []networkingv1.Ingress{
		ingress("cloud", "cloud.example.com", "cloud", "auth-login@kubernetescrd, auth-filter@kubernetescrd, gone@kubernetescrd"), ingress("nas", "nas.example.com", "nas", ""),
	}
	return c
}

func item(t *testing.T, g Graph, id string) *Item {
	t.Helper()
	for _, it := range g.Items {
		if it.ID == id {
			return it
		}
	}
	t.Fatalf("%s is not on the map", id)
	return nil
}

// lose makes a node stop reporting, and the pods it holds stop being ready.
func (c *Cluster) lose(name string) {
	for i := range c.Nodes.Items {
		if c.Nodes.Items[i].Name == name {
			c.Nodes.Items[i].Status.Conditions[0] = corev1.NodeCondition{Type: corev1.NodeReady, Status: corev1.ConditionUnknown, Message: "Kubelet stopped posting node status."}
		}
	}
	for i := range c.Pods.Items {
		if c.Pods.Items[i].Spec.NodeName == name {
			c.Pods.Items[i].Status.Conditions[0].Status = corev1.ConditionFalse
		}
	}
}

func (c *Cluster) stop(name string) {
	for i := range c.Deployments.Items {
		if c.Deployments.Items[i].Name == name {
			c.Deployments.Items[i].Status.ReadyReplicas = 0
		}
	}
}

func TestDependencies(t *testing.T) {
	g := Build(sample())
	got := map[string]bool{}
	for _, e := range g.Edges {
		line := e.From + " " + e.Relation + " " + e.To
		if e.Soft {
			line += " (soft)"
		}
		got[line] = true
	}
	for _, want := range []string{
		cloud + " served by " + app, cloud + " exposed by Entry//traefik", cloud + " authenticated by " + login, cloud + " filtered by Deployment/web/cache (soft)",
		"Entry//traefik served by " + proxy, app + " depends on " + db, app + " depends on Deployment/web/cache", app + " depends on " + login,
		app + " mounts " + pool, pool + " hosted by " + nas, pool + " managed by Provider//nas (soft)", "VM/infra/a1 managed by Provider//pve (soft)", "Machine//alpha managed by Provider//pve (soft)", db + " mounts Volume/web/data-db-0",
		"Volume/web/data-db-0 replica on Storage//Longhorn a1 (soft)", "Storage//Longhorn a1 runs on Node//a1", app + " runs on Node//a1 (soft)",
		"Node//a1 runs on VM/infra/a1", "VM/infra/a1 hosted by Machine//alpha", nasPage + " served by Service/web/nas", "Service/web/nas hosted by " + nas,
		"Provider//pve reached via " + nasPage, "Provider//nas reached via " + nas,
	} {
		if !got[want] {
			t.Errorf("missing: %s", want)
		}
	}
	// 20 above, and: nas exposed, two more VMs with their node and host (4), the other replica and its node, four more pods, two more VMs and
	// one more host under their ProviderConfig.
	if len(got) != 37 {
		t.Errorf("%d relations, want 37: %v", len(got), got)
	}
	if len(g.Incidents) != 0 {
		t.Errorf("incidents = %+v in a healthy cluster", g.Incidents)
	}
	if it := item(t, g, cloud); !slices.Equal(it.Places, []string{"Machine//alpha"}) {
		t.Errorf("the route is on %v", it.Places)
	}
	if it := item(t, g, "Storage//Longhorn b1"); it.Detail != "1 replica" || !slices.Equal(it.Places, []string{"Machine//beta"}) {
		t.Errorf("Longhorn on b1 = %+v", it)
	}
	if it := item(t, g, "Provider//spare"); it.State != StateUnknown {
		t.Errorf("a ProviderConfig without resources is %s", it.State)
	}
}

func TestStacks(t *testing.T) {
	c := sample()
	labelled := deployment("one", "api")
	labelled.Labels = map[string]string{"app.kubernetes.io/part-of": "shop"}
	tracked := deployment("two", "worker")
	tracked.Labels = map[string]string{"argocd.argoproj.io/instance": "shop-prod"}
	c.Deployments.Items = append(c.Deployments.Items, labelled, tracked, deployment("one", "redis"), deployment("two", "redis"))
	g := Build(c)
	for id, want := range map[string]string{
		app: "cloud", db: "db", "Deployment/one/api": "shop", "Deployment/two/worker": "shop-prod",
		"Deployment/one/redis": "one/redis", "Deployment/two/redis": "two/redis", cloud: "",
	} {
		if got := item(t, g, id).Stack; got != want {
			t.Errorf("stack of %s = %q, want %q", id, got, want)
		}
	}
}

func TestIncidents(t *testing.T) {
	waiting := func(c *Cluster) {
		c.stop("login")
		c.Pods.Items[2].Status.Conditions[0].Status = corev1.ConditionFalse
		c.Pods.Items[2].Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "login", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}}}
	}
	for name, tc := range map[string]struct {
		change   func(*Cluster)
		want     string // The item, its state and its message; nothing when there is no incident.
		affected string // One item that the incident must reach.
		spared   string // One item that it must not reach.
	}{
		"a crashing pod": {waiting, login + " failing CrashLoopBackOff", cloud, nasPage},
		"a lost host": {func(c *Cluster) {
			c.lose("a1")
			c.lose("a2")
			c.stop("cloud")
			c.stop("cache")
			c.stop("login")
		}, "Machine//alpha failing all 2 nodes are not ready", cloud, db},
		"a lost node":               {func(c *Cluster) { c.lose("a2"); c.stop("login") }, "Node//a2 failing not ready: Kubelet stopped posting node status.", app, db},
		"a stopped virtual machine": {func(c *Cluster) { c.lose("a2"); c.stop("login"); c.Managed[1].Observed["state"] = "stopped" }, "VM/infra/a2 failing stopped", login, db},
		"a cordoned node":           {func(c *Cluster) { c.Nodes.Items[0].Spec.Unschedulable = true }, "Node//a1 degraded cordoned", "", app},
		"an unreachable device": {func(c *Cluster) {
			c.Managed[3].Failing, c.Managed[3].Unreachable, c.Managed[3].Message = true, true, "no route to host"
		}, nas + " failing 1 of 1 resources not synced: no route to host", cloud, db},
		"an expired credential": {func(c *Cluster) { c.Managed[3].Failing, c.Managed[3].Message = true, "HTTP 401" }, "Provider//nas degraded 1 of 1 resources not synced: HTTP 401", "", cloud},
		"a missing replica": {func(c *Cluster) {
			_ = unstructured.SetNestedField(c.Longhorn.Items[0].Object, "degraded", "status", "robustness")
		}, "Volume/web/data-db-0 degraded replica missing", "", db},
		"a lost volume": {func(c *Cluster) {
			_ = unstructured.SetNestedField(c.Longhorn.Items[0].Object, "faulted", "status", "robustness")
		}, "Volume/web/data-db-0 failing no healthy replica", cloud, login},
		"a missing claim":       {func(c *Cluster) { c.Claims.Items = nil }, "Volume/web/data-db-0 failing claim not found", db, login},
		"a pending claim":       {func(c *Cluster) { c.Claims.Items[0].Status.Phase = corev1.ClaimPending }, "Volume/web/data-db-0 failing claim pending", db, login},
		"a Service without pod": {func(c *Cluster) { c.Ingresses.Items[1].Spec.Rules[0].HTTP.Paths[0].Backend.Service.Name = "gone" }, nasPage + " failing no endpoint for Service gone", "Provider//pve", cloud},
		"a workload at zero":    {func(c *Cluster) { zero := int32(0); c.Deployments.Items[2].Spec.Replicas = &zero }, "", "", cloud},
		"kinds that cannot be read": {func(c *Cluster) {
			c.Services.Items, c.Claims.Items = nil, nil
			c.Unread["services"], c.Unread["persistentvolumeclaims"] = true, true
		}, "", "", cloud},
	} {
		t.Run(name, func(t *testing.T) {
			c := sample()
			tc.change(c)
			g := Build(c)
			if tc.want == "" {
				if len(g.Incidents) != 0 {
					t.Fatalf("incidents = %+v, want none", g.Incidents)
				}
				return
			}
			if len(g.Incidents) != 1 {
				t.Fatalf("%d incidents, want one: %+v", len(g.Incidents), g.Incidents)
			}
			it, affected := item(t, g, g.Incidents[0].Item), g.Incidents[0].Affected
			if got := it.ID + " " + it.State + " " + it.Message; got != tc.want {
				t.Errorf("incident = %q, want %q", got, tc.want)
			}
			if tc.affected != "" && !slices.Contains(affected, tc.affected) || slices.Contains(affected, tc.spared) {
				t.Errorf("affected = %v, want %q and not %q", affected, tc.affected, tc.spared)
			}
		})
	}
}

// What kbridge manages is on the map whatever its kind, next to what Kubernetes knows of the same thing.
func TestManagedResources(t *testing.T) {
	c := sample()
	resource := func(config, kind, name, state string, observed map[string]any) Managed {
		return Managed{Ref: Ref{Group: config, Kind: kind, Namespace: "infra", Name: name}, ProviderConfig: config, State: state, Observed: observed}
	}
	c.Providers = append(c.Providers, Provider{Name: "home", Provider: "home-assistant", Endpoint: "https://cloud.example.com/api"}, Provider{Name: "inside", Provider: "grafana", Endpoint: "http://cache.web.svc:80"}, Provider{Name: "dns", Provider: "cloudflare", Endpoint: "https://api.example.net"})
	c.Managed = append(c.Managed, dataset("deep", "pool/cloud"), dataset("other", "pool/cl"),
		resource("pve", "Storage", "local", "", map[string]any{"node": "beta"}), resource("pve", "Storage", "shared", "", nil),
		resource("home", "Automation", "lights", StateDrifted, nil), resource("inside", "Dashboard", "main", "", nil),
		resource("dns", "Record", "cloud", "", map[string]any{"name": "Cloud.example.com"}))
	g := Build(c)
	got := map[string]bool{}
	for _, e := range g.Edges {
		got[e.From+" "+e.Relation+" "+e.To] = true
	}
	for edge, want := range map[string]bool{
		app + " mounts Resource/infra/Dataset.storage/deep": true, app + " mounts " + pool: false, app + " mounts Resource/infra/Dataset.storage/other": false,
		"Resource/infra/Storage.pve/local hosted by Machine//beta": true, "Resource/infra/Storage.pve/shared hosted by " + nasPage: false,
		"Resource/infra/Automation.home/lights hosted by " + cloud: true, "Resource/infra/Dashboard.inside/main hosted by Deployment/web/cache": true,
		cloud + " resolved by Resource/infra/Record.dns/cloud": true, "Resource/infra/Record.dns/cloud managed by Provider//dns": true,
	} {
		if got[edge] != want {
			t.Errorf("%s: %v, want %v", edge, got[edge], want)
		}
	}
	if len(g.Incidents) != 0 {
		t.Errorf("a drift is not an outage: %+v", g.Incidents)
	}
	if it := item(t, g, "Resource/infra/Automation.home/lights"); it.State != StateDrifted || it.Detail != "Automation" || it.Managed == nil {
		t.Errorf("automation = %+v", it)
	}
}

// Without a managed resource for a directory, a volume leads to its NFS server.
func TestNFSWithoutDataset(t *testing.T) {
	c := sample()
	c.Deployments.Items[0].Spec.Template.Spec.Volumes[0].NFS.Path = "/export"
	if it := item(t, Build(c), "Storage//NFS 192.0.2.5"); !slices.Equal(it.Places, []string{nas}) {
		t.Errorf("NFS = %+v", it)
	}
}

// A volume keeps working on its other replica, and fails with its last one.
func TestLonghornReplicas(t *testing.T) {
	c := sample()
	c.lose("a1")
	c.stop("cloud")
	c.stop("cache")
	_ = unstructured.SetNestedField(c.Longhorn.Items[0].Object, "degraded", "status", "robustness")
	g := Build(c)
	if len(g.Incidents) != 1 || g.Incidents[0].Item != "Node//a1" || !slices.Contains(g.Incidents[0].Affected, "Volume/web/data-db-0") {
		t.Errorf("incidents = %+v, want the node with the degraded volume", g.Incidents)
	}
	if it := item(t, g, "Storage//Longhorn a1"); it.State != StateFailing {
		t.Errorf("Longhorn on a lost node is %s", it.State)
	}
	if it := item(t, g, db); len(it.Causes) != 0 {
		t.Errorf("the database has a replica left, and is reported as impacted by %v", it.Causes)
	}
}

func TestBarePodsAnswer(t *testing.T) {
	c := sample()
	c.Services.Items = append(c.Services.Items, service("web", "bare", "bare"))
	c.Slices.Items = append(c.Slices.Items, discoveryv1.EndpointSlice{
		ObjectMeta: metav1.ObjectMeta{Namespace: "web", Labels: map[string]string{discoveryv1.LabelServiceName: "bare"}}, Endpoints: []discoveryv1.Endpoint{{Addresses: []string{"10.0.0.1"}}},
	})
	c.Ingresses.Items = append(c.Ingresses.Items, ingress("bare", "bare.example.com", "bare", ""))
	if it := item(t, Build(c), "Route/traefik/bare.example.com"); it.State != StateOK {
		t.Errorf("a route to bare pods is %s: %s", it.State, it.Message)
	}
}

// Two workloads that need each other fail together: they are one incident, not two and not none.
func TestMutualFailureIsOneIncident(t *testing.T) {
	c := sample()
	c.Deployments.Items = append(c.Deployments.Items, deployment("x", "left", "RIGHT_URL", "http://right.x.svc"), deployment("x", "right", "LEFT_URL", "http://left.x.svc"))
	c.Services.Items = append(c.Services.Items, service("x", "left", "left"), service("x", "right", "right"))
	c.stop("left")
	c.stop("right")
	g := Build(c)
	if len(g.Incidents) != 1 || g.Incidents[0].Item != "Deployment/x/left" || !slices.Equal(g.Incidents[0].Affected, []string{"Deployment/x/right"}) {
		t.Errorf("incidents = %+v", g.Incidents)
	}
	if it := item(t, g, "Deployment/x/left"); it.Message != "no pod created" {
		t.Errorf("message = %q", it.Message)
	}
}

func TestPodProblem(t *testing.T) {
	unready := corev1.PodCondition{Type: corev1.PodReady, Status: corev1.ConditionFalse}
	for want, status := range map[string]corev1.PodStatus{
		"":                                       {Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
		"unschedulable: 0/3 nodes are available": {Conditions: []corev1.PodCondition{unready, {Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Message: "0/3 nodes are available"}}},
		"container web is not ready":             {Conditions: []corev1.PodCondition{unready}, ContainerStatuses: []corev1.ContainerStatus{{Name: "web", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}},
		"starting":                               {Conditions: []corev1.PodCondition{unready}, ContainerStatuses: []corev1.ContainerStatus{{State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}}}}},
	} {
		if got, _ := podProblem(&corev1.Pod{Status: status}); got != want {
			t.Errorf("podProblem() = %q, want %q", got, want)
		}
	}
}

// Without kbridge resources for the machines, the zone of the nodes tells where they are, and a node without a zone stands for itself.
func TestNodesWithoutVirtualMachines(t *testing.T) {
	c := sample()
	c.Managed = nil
	c.Nodes.Items[0].Labels = map[string]string{corev1.LabelTopologyZone: "rack-1"}
	g := Build(c)
	if got := item(t, g, app).Places; !slices.Equal(got, []string{"Machine//rack-1"}) {
		t.Errorf("%s is on %v", app, got)
	}
	if got := item(t, g, db).Places; !slices.Equal(got, []string{"Node//b1"}) {
		t.Errorf("%s is on %v", db, got)
	}
}

func TestEntryFoundByItsAddress(t *testing.T) {
	c := sample()
	c.Deployments.Items[3].Spec.Template.Spec.Containers[0].Args = nil
	lb := service("edge", "traefik", "traefik")
	lb.Status.LoadBalancer.Ingress = []corev1.LoadBalancerIngress{{IP: "192.0.2.100"}}
	c.Services.Items = append(c.Services.Items, lb)
	c.Ingresses.Items[0].Status.LoadBalancer.Ingress = []networkingv1.IngressLoadBalancerIngress{{IP: "192.0.2.100"}}
	c.stop("traefik")
	g := Build(c)
	if len(g.Incidents) != 1 || g.Incidents[0].Item != proxy || !slices.Contains(g.Incidents[0].Affected, cloud) {
		t.Errorf("incidents = %+v, want the proxy", g.Incidents)
	}
}

// reader answers the lists of a cluster without the kinds of Traefik and Longhorn, and refuses the pods.
type reader struct{ client.Reader }

func (reader) List(_ context.Context, l client.ObjectList, _ ...client.ListOption) error {
	switch l.(type) {
	case *corev1.PodList:
		return errors.New("forbidden")
	case *unstructured.UnstructuredList:
		return &meta.NoKindMatchError{}
	}
	return nil
}

func TestReadReportsWhatIsRefused(t *testing.T) {
	c, problems := Read(context.Background(), reader{})
	if !slices.Equal(problems, []string{"map: listing pods: forbidden"}) || !c.Unread["pods"] || len(c.Unread) != 1 {
		t.Errorf("problems = %q, unread = %v", problems, c.Unread)
	}
}

func TestRoleAllowsWhatTheMapReads(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/ui-map/rbac.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var role rbacv1.ClusterRole
	if err := yaml.Unmarshal([]byte(strings.Split(string(raw), "\n---\n")[0]), &role); err != nil {
		t.Fatal(err)
	}
	var allowed, read []string
	for _, r := range role.Rules {
		if !slices.Equal(r.Verbs, []string{"list"}) {
			t.Errorf("verbs of %v = %v, want list only", r.Resources, r.Verbs)
		}
		for _, name := range r.Resources {
			allowed = append(allowed, strings.TrimSuffix(name+"."+r.APIGroups[0], "."))
		}
	}
	for _, l := range (&Cluster{}).lists() {
		read = append(read, l.name)
	}
	slices.Sort(allowed)
	slices.Sort(read)
	if !slices.Equal(allowed, read) {
		t.Errorf("the role allows %v, the map reads %v", allowed, read)
	}
}

// The ports come from the containers and from the Services, and a relation carries the one that it uses.
func TestPorts(t *testing.T) {
	c := sample()
	web := &c.Deployments.Items[0].Spec.Template.Spec
	web.Containers[0].Ports = []corev1.ContainerPort{{Name: "http", ContainerPort: 8080}, {Name: "metrics", ContainerPort: 9100}, {Name: "dns", ContainerPort: 53, Protocol: corev1.ProtocolUDP}}
	web.Containers[0].Env = append(web.Containers[0].Env, corev1.EnvVar{Name: "API", Value: "http://login.auth.svc.cluster.local:9000/x"}, corev1.EnvVar{Name: "BROKER", Value: "mqtt://broker"})
	c.Deployments.Items[1].Spec.Template.Spec.HostNetwork = true
	c.Deployments.Items[1].Spec.Template.Spec.Containers[0].Ports = []corev1.ContainerPort{{ContainerPort: 6379}}
	ports := func(name string, list ...corev1.ServicePort) *corev1.Service {
		for i := range c.Services.Items {
			if c.Services.Items[i].Name == name {
				c.Services.Items[i].Spec.Ports = list
				return &c.Services.Items[i]
			}
		}
		t.Fatalf("no Service %s", name)
		return nil
	}
	ports("cloud", corev1.ServicePort{Name: "web", Port: 80, TargetPort: intstr.FromString("http")}, corev1.ServicePort{Port: 81, TargetPort: intstr.FromString("gone")})
	ports("cache", corev1.ServicePort{Name: "6379", Port: 6379})
	ports("db", corev1.ServicePort{Name: "sql", Port: 3306, TargetPort: intstr.FromInt32(3307)}).Spec.ClusterIP = corev1.ClusterIPNone
	balanced := ports("login", corev1.ServicePort{Port: 9000, TargetPort: intstr.FromInt32(9001), NodePort: 30900}, corev1.ServicePort{Port: 9443})
	balanced.Spec.Type = corev1.ServiceTypeLoadBalancer
	c.Deployments.Items = append(c.Deployments.Items, deployment("web", "broker"))
	c.Services.Items = append(c.Services.Items, service("web", "broker", "broker"))
	ports("broker", corev1.ServicePort{Port: 1883}, corev1.ServicePort{Port: 9001})
	c.Ingresses.Items[0].Spec.Rules[0].HTTP.Paths[0].Backend.Service.Port.Name = "web"
	c.Ingresses.Items[1].Spec.Rules[0].HTTP.Paths[0].Backend.Service.Port.Number = 80
	ports("nas", corev1.ServicePort{Port: 80, TargetPort: intstr.FromInt32(8443)})
	g := Build(c)

	for id, want := range map[string]string{
		app:                    "[{53 UDP dns []} {8080 TCP http [Service cloud:80]} {9100 TCP metrics []}]",
		"Deployment/web/cache": "[{6379 TCP  [host port 6379 Service cache:6379]}]",
		db:                     "[{3307 TCP sql [Service db:3306]}]",
		login:                  "[{9001 TCP  [LoadBalancer login:9000, node port 30900]} {9443 TCP  [LoadBalancer login:9443]}]",
		"Service/web/nas":      "[{8443 TCP  [Service nas:80]}]",
	} {
		if got := fmt.Sprint(item(t, g, id).Ports); got != want {
			t.Errorf("ports of %s = %s, want %s", id, got, want)
		}
	}
	got := map[string]string{}
	for _, e := range g.Edges {
		got[e.From+" "+e.Relation+" "+e.To] = e.Port
	}
	for edge, want := range map[string]string{
		cloud + " served by " + app: "8080", nasPage + " served by Service/web/nas": "8443", cloud + " authenticated by " + login: "9001",
		app + " depends on Deployment/web/cache": "6379", app + " depends on " + db: "3307", app + " depends on Deployment/web/broker": "1883", app + " depends on " + login: "9001",
		cloud + " filtered by Deployment/web/cache": "", app + " mounts " + pool: "", "Provider//nas reached via " + nas: "443",
	} {
		if port, ok := got[edge]; !ok || port != want {
			t.Errorf("%s: port %q (found: %v), want %q", edge, port, ok, want)
		}
	}
}

// The annotation works on every kind of resource, and what it names may be of every kind too.
func TestDeclaredDependencies(t *testing.T) {
	c := sample()
	note := func(list string) map[string]string { return map[string]string{api.AnnotationDependsOn: list} }
	c.Deployments.Items[0].Annotations = note("auth/login:9000,\n  data-db-0  pool, cache, absent, other/db, cloud")
	c.Deployments.Items[1].Spec.Template.Annotations = note("nas.example.com:443")
	c.Deployments.Items[1].Spec.Template.Spec.Containers[0].Ports = []corev1.ContainerPort{{ContainerPort: 6379}}
	c.Services.Items[2].Annotations = note("nas") // The Service of the database.
	c.Ingresses.Items[1].Annotations = note("infra/a1")
	c.Claims.Items[0].Annotations = note("infra/pool")
	c.Claims.Items = append(c.Claims.Items, corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Namespace: "web", Name: "unused", Annotations: note("db")}})
	c.Managed[3].DependsOn = "web/db"
	g := Build(c)
	got := map[string]string{}
	for _, e := range g.Edges {
		if e.Relation == relUses {
			got[e.From+" "+e.To] = e.Port
		}
	}
	want := map[string]string{
		app + " " + login: "9000", app + " Volume/web/data-db-0": "", app + " Deployment/web/cache": "6379", app + " " + db: "",
		"Deployment/web/cache " + nasPage: "443", db + " Service/web/nas": "", nasPage + " VM/infra/a1": "", "Volume/web/data-db-0 " + pool: "", pool + " " + db: "",
	}
	if !maps.Equal(got, want) {
		t.Errorf("dependencies = %v, want %v", got, want)
	}
	if missing := item(t, g, app).Missing; !slices.Equal(missing, []string{"pool", "absent", "other/db"}) {
		t.Errorf("missing = %q", missing)
	}
	c.Unread["services"] = true
	if missing := item(t, Build(c), app).Missing; missing != nil {
		t.Errorf("missing = %q, although a kind could not be read", missing)
	}
}

// A device takes the name of its ProviderConfig, or of the only Service that points to it.
func TestDeviceNames(t *testing.T) {
	c := sample()
	for name, addresses := range map[string][]string{"switch-service": {"192.0.2.7"}, "one": {"192.0.2.8"}, "two": {"192.0.2.8"}} {
		c.Services.Items = append(c.Services.Items, service("web", name, ""))
		c.Slices.Items = append(c.Slices.Items, discoveryv1.EndpointSlice{
			ObjectMeta: metav1.ObjectMeta{Namespace: "web", Labels: map[string]string{discoveryv1.LabelServiceName: name}}, Endpoints: []discoveryv1.Endpoint{{Addresses: addresses}},
		})
	}
	outside := service("web", "outside", "")
	outside.Spec.Type, outside.Spec.ExternalName = corev1.ServiceTypeExternalName, "printer.example.net"
	c.Services.Items = append(c.Services.Items, outside)
	g := Build(c)
	for id, want := range map[string]string{nas: "nas 192.0.2.5", "Device//192.0.2.7": "switch 192.0.2.7", "Device//192.0.2.8": "192.0.2.8 ", "Device//printer.example.net": "printer.example.net "} {
		if it := item(t, g, id); it.Name+" "+it.Detail != want {
			t.Errorf("%s is named %q, want %q", id, it.Name+" "+it.Detail, want)
		}
	}
	c.Providers[1].DisplayName = "Attic"
	if it := item(t, Build(c), nas); it.Name != "Attic" {
		t.Errorf("the NAS is named %q", it.Name)
	}
}

func TestTargets(t *testing.T) {
	c := sample()
	c.Ingresses.Items[0].Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{"*.example.com"}}}
	assets := ingress("assets", "cloud.example.com", "cloud", "")
	assets.Spec.Rules[0].HTTP.Paths[0].Path = "/assets"
	health := ingress("health", "health.example.com", "cloud", "")
	health.Annotations[api.AnnotationProbe] = "/healthz"
	root := ingress("root", "health.example.com", "cloud", "")
	silent := ingress("silent", "silent.example.com", "cloud", "")
	silent.Annotations[api.AnnotationProbe] = "false"
	wildcard := ingress("any", "*.example.com", "cloud", "")
	c.Ingresses.Items = append([]networkingv1.Ingress{assets}, append(c.Ingresses.Items, wildcard, health, root, silent)...)
	for i := range c.Nodes.Items {
		c.Nodes.Items[i].Status.Addresses = []corev1.NodeAddress{{Type: corev1.NodeHostName, Address: "x"}, {Type: corev1.NodeInternalIP, Address: fmt.Sprintf("192.0.2.%d", 20+i)}}
	}
	c.lose("a1")
	edge := service("edge", "traefik", "traefik")
	edge.Spec.ClusterIP = "198.51.100.1"
	edge.Spec.Ports = []corev1.ServicePort{{Port: 443, NodePort: 30443}, {Port: 443, Protocol: corev1.ProtocolUDP}, {Port: 80}}
	edge.Status.LoadBalancer.Ingress = []corev1.LoadBalancerIngress{{IP: "192.0.2.100"}}
	c.Services.Items = append(c.Services.Items, edge)
	want := []Target{
		{Route: cloud, URL: "https://cloud.example.com/", Via: []string{"192.0.2.100:443", "192.0.2.21:30443", "198.51.100.1:443"}, Login: true},
		{Route: nasPage, URL: "http://nas.example.com/", Via: []string{"192.0.2.100:80", "198.51.100.1:80"}},
		{Route: "Route/traefik/health.example.com", URL: "http://health.example.com/healthz", Via: []string{"192.0.2.100:80", "198.51.100.1:80"}},
	}
	if got := Draw(c).Targets(); !reflect.DeepEqual(got, want) {
		t.Errorf("targets = %+v, want %+v", got, want)
	}
}

// A measure decides whether a route works, and the dependencies explain why it does not.
func TestMeasures(t *testing.T) {
	down := map[string]Probe{cloud: {Down: true, Answer: "HTTP 502", Since: "2026-01-02T00:00:00Z"}}
	for name, tc := range map[string]struct {
		change func(*Cluster)
		probes map[string]Probe
		want   string // The incident and what it affects among the route and the application.
		state  string // The state of the route.
	}{
		"a route that fails alone":              {func(*Cluster) {}, down, cloud + " HTTP 502 []", StateFailing},
		"a route that fails with a database":    {func(c *Cluster) { c.stop("cache") }, down, "Deployment/web/cache no pod created [" + app + " " + cloud + "]", StateFailing},
		"a route that still answers":            {func(c *Cluster) { c.stop("cache") }, map[string]Probe{cloud: {Answer: "HTTP 200"}, "Route/x/gone": {}}, "Deployment/web/cache no pod created [" + app + " " + cloud + "]", StateOK},
		"a workload stopped on purpose":         {func(c *Cluster) { zero := int32(0); c.Deployments.Items[0].Spec.Replicas = &zero }, down, "", StateIdle},
		"a route without endpoint that answers": {func(c *Cluster) { c.Ingresses.Items[0].Spec.Rules[0].HTTP.Paths[0].Backend.Service.Name = "gone" }, map[string]Probe{cloud: {Answer: "HTTP 200"}}, "", StateOK},
		"a login that answers for nothing":      {func(c *Cluster) { c.Ingresses.Items[0].Spec.Rules[0].HTTP.Paths[0].Backend.Service.Name = "gone" }, map[string]Probe{cloud: {Answer: "HTTP 302", Login: true}}, cloud + " no endpoint for Service gone []", StateFailing},
	} {
		c := sample()
		tc.change(c)
		g := Draw(c).Finish(tc.probes)
		got := ""
		for _, i := range g.Incidents {
			affected := slices.DeleteFunc(slices.Clone(i.Affected), func(id string) bool { return id != app && id != cloud })
			got += fmt.Sprint(i.Item, " ", item(t, g, i.Item).Message, " ", affected)
		}
		if it := item(t, g, cloud); got != tc.want || it.State != tc.state || it.Probe == nil {
			t.Errorf("%s: incidents = %q, want %q; the route is %s, want %s", name, got, tc.want, it.State, tc.state)
		}
	}
}

// The page that a workload gives to the kubelet is the one to ask, when the route leads to its port.
func TestHealthPaths(t *testing.T) {
	get := func(path string, port intstr.IntOrString) *corev1.Probe {
		return &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: path, Port: port}}}
	}
	web, number, other := intstr.FromString("web"), intstr.FromInt32(8080), intstr.FromInt32(9090)
	for name, tc := range map[string]struct {
		ready, live *corev1.Probe
		change      func(*networkingv1.Ingress)
		want        string
	}{
		"readiness":         {get("/ready", web), get("/live", number), nil, "/ready"},
		"liveness only":     {nil, get("/live?full=true", number), nil, "/live?full=true"},
		"another port":      {get("/ready", other), nil, nil, "/"},
		"not HTTP":          {&corev1.Probe{ProbeHandler: corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: number}}}, nil, nil, "/"},
		"no probe":          {nil, nil, nil, "/"},
		"annotated":         {get("/ready", web), nil, func(i *networkingv1.Ingress) { i.Annotations[api.AnnotationProbe] = "/" }, "/"},
		"a part of the app": {get("/ready", web), nil, func(i *networkingv1.Ingress) { i.Spec.Rules[0].HTTP.Paths[0].Path = "/api" }, "/api"},
	} {
		c := sample()
		container := &c.Deployments.Items[0].Spec.Template.Spec.Containers[0]
		container.Ports = []corev1.ContainerPort{{Name: "web", ContainerPort: 8080}}
		container.ReadinessProbe, container.LivenessProbe = tc.ready, tc.live
		c.Services.Items[0].Spec.Ports = []corev1.ServicePort{{Port: 80, TargetPort: web}}
		if tc.change != nil {
			tc.change(&c.Ingresses.Items[0])
		}
		m := Draw(c)
		if got := m.Targets()[0].URL; got != "http://cloud.example.com"+tc.want {
			t.Errorf("%s: asked %s, want %s", name, got, tc.want)
		}
		if it := item(t, m.Finish(nil), app); it.Unchecked != (tc.ready == nil) {
			t.Errorf("%s: unchecked = %v", name, it.Unchecked)
		}
	}
}
