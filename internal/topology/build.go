package topology

import (
	"cmp"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
)

// These relations name the edges in the interface.
const (
	relRunsOn     = "runs on"
	relHostedBy   = "hosted by"
	relServedBy   = "served by"
	relEntersBy   = "exposed by"
	relLoginBy    = "authenticated by"
	relFilteredBy = "filtered by"
	relUses       = "depends on"
	relMounts     = "mounts"
	relStores     = "stored on"
	relReplicaOn  = "replica on"
	relReachedBy  = "reached via"
	relManagedBy  = "managed by"
	relResolvedBy = "resolved by"
)

// builder draws the map from one reading of the cluster.
type builder struct {
	*graph
	cluster   *Cluster
	workloads []*workload
	// machineOf gives the item that holds each node: its machine, or the node itself.
	machineOf map[string]string
	services  map[string]*corev1.Service
	managed   []managedItem
	// endpoints gives what each ProviderConfig leads to, and unreachable the ones that do not answer.
	endpoints   map[string][]string
	unreachable map[string]bool
	routes      []Target
	// chosen tells the routes whose Ingress gives the path to measure.
	chosen map[string]bool
}

// Map is a cluster drawn from what its objects declare, before any measure.
type Map struct{ b *builder }

// Build draws the map of a cluster without measuring anything.
func Build(cluster *Cluster) Graph { return Draw(cluster).Finish(nil) }

// Targets lists the routes to measure.
func (m Map) Targets() []Target { return m.b.routes }

// Finish adds the measures of the routes, by item, and explains the outages.
func (m Map) Finish(probes map[string]Probe) Graph {
	m.b.apply(probes)
	return m.b.finish()
}

// Draw reads the relations of a cluster.
func Draw(cluster *Cluster) Map {
	b := &builder{
		graph: newGraph(), cluster: cluster, machineOf: map[string]string{}, services: map[string]*corev1.Service{},
		endpoints: map[string][]string{}, unreachable: map[string]bool{}, chosen: map[string]bool{},
	}
	for i := range cluster.Services.Items {
		s := &cluster.Services.Items[i]
		b.services[s.Namespace+"/"+s.Name] = s
	}
	b.addProviders()
	b.addNodes()
	b.addManaged()
	b.addWorkloads()
	b.nameStacks()
	b.addVolumes()
	b.addServices()
	b.addPorts()
	b.addRoutes()
	b.linkWorkloads()
	b.linkProviders()
	b.linkManaged()
	b.linkDeclared()
	return Map{b}
}

// addProviders adds the ProviderConfigs. Their resources tell whether the API behind them answers: one that refuses a
// request, because a credential expired for example, still runs.
func (b *builder) addProviders() {
	for _, p := range b.cluster.Providers {
		it := Item{Kind: KindProvider, Name: p.Name, Detail: p.Provider}
		total, failing, unreachable := 0, 0, 0
		for _, m := range b.cluster.Managed {
			if m.ProviderConfig != p.Name {
				continue
			}
			total++
			if m.Failing {
				failing++
				it.Message = m.Message
			}
			if m.Unreachable {
				unreachable++
			}
		}
		switch {
		case total == 0:
			it.State = StateUnknown
		case unreachable == total:
			it.State, b.unreachable[p.Name] = StateFailing, true
		case failing > 0:
			it.State = StateDegraded
		}
		if failing > 0 {
			it.Message = fmt.Sprintf("%d of %d resources not synced: %s", failing, total, it.Message)
		}
		b.add(it)
	}
}

// addNodes adds the nodes, the virtual machines, and the machines that hold both.
func (b *builder) addNodes() {
	vms := map[string]*Item{}
	for _, m := range b.cluster.Managed {
		if m.Ref.Kind != vmKind {
			continue
		}
		vm, machine := b.addVM(m)
		name, _ := m.Observed["name"].(string)
		vms[strings.ToLower(name)] = vm
		b.link(vm.ID, machine, relHostedBy, false)
		provider := id(KindProvider, "", m.ProviderConfig)
		b.link(vm.ID, provider, relManagedBy, true)
		b.link(machine, provider, relManagedBy, true)
	}
	held := map[string][]*Item{}
	for i := range b.cluster.Nodes.Items {
		n := &b.cluster.Nodes.Items[i]
		it := b.add(nodeItem(n))
		machine := ""
		if vm := vms[strings.ToLower(n.Name)]; vm != nil {
			b.link(it.ID, vm.ID, relRunsOn, false)
			machine = vm.Places[0]
		} else if zone := n.Labels[corev1.LabelTopologyZone]; zone != "" {
			machine = b.add(Item{Kind: KindMachine, Name: zone}).ID
			b.link(it.ID, machine, relHostedBy, false)
		}
		if machine == "" {
			b.machineOf[n.Name] = it.ID
			continue
		}
		it.place(machine)
		b.machineOf[n.Name] = machine
		held[machine] = append(held[machine], it)
	}
	for machine, nodes := range held {
		b.checkMachine(b.items[machine], nodes)
	}
}

// addVM adds a virtual machine and what it runs on.
func (b *builder) addVM(m Managed) (*Item, string) {
	host, _ := m.Observed["node"].(string)
	if host == "" {
		host = "unknown"
	}
	machine := b.add(Item{Kind: KindMachine, Name: host}).ID
	ref := m.Ref
	it := Item{Kind: KindVM, Name: ref.Name, Namespace: ref.Namespace, State: syncState(m), Message: m.Message, Managed: &ref}
	if cores, memory := m.Observed["cores"], m.Observed["memory"]; cores != nil && memory != nil {
		it.Detail = fmt.Sprintf("%v cores, %v MiB", cores, memory)
	}
	if m.Observed["state"] == "stopped" {
		it.State, it.Message = StateIdle, "stopped"
	}
	vm := b.add(it)
	vm.place(machine)
	return vm, machine
}

// nodeItem describes a node of the cluster.
func nodeItem(n *corev1.Node) Item {
	role := "worker"
	if _, ok := n.Labels["node-role.kubernetes.io/control-plane"]; ok {
		role = "control plane"
	}
	it := Item{Kind: KindNode, Name: n.Name, Detail: role + ", " + n.Status.NodeInfo.KubeletVersion}
	for _, c := range n.Status.Conditions {
		switch {
		case c.Type == corev1.NodeReady && c.Status != corev1.ConditionTrue:
			it.State, it.Message, it.Since = StateFailing, "not ready: "+c.Message, stamp(c.LastTransitionTime)
		case c.Type != corev1.NodeReady && c.Status == corev1.ConditionTrue && it.State == "":
			it.State, it.Message, it.Since = StateDegraded, c.Reason+": "+c.Message, stamp(c.LastTransitionTime)
		}
	}
	if n.Spec.Unschedulable && it.State == "" {
		it.State, it.Message = StateDegraded, "cordoned"
	}
	return it
}

// checkMachine blames the machine when every node it holds is lost, and the virtual machine that is stopped otherwise.
func (b *builder) checkMachine(machine *Item, nodes []*Item) {
	lost, stopped := 0, false
	for _, n := range nodes {
		if n.State != StateFailing {
			continue
		}
		lost++
		for _, e := range b.needs[n.ID] {
			if vm := b.items[e.To]; vm.Kind == KindVM && vm.State == StateIdle {
				vm.State, stopped = StateFailing, true
			}
		}
	}
	if lost > 1 && lost == len(nodes) && !stopped {
		machine.State, machine.Since = StateFailing, nodes[0].Since
		machine.Message = fmt.Sprintf("all %d nodes are not ready", lost)
	}
}

// addServices adds the Services that point outside the cluster, and the devices behind them.
func (b *builder) addServices() {
	for i := range b.cluster.Services.Items {
		s := &b.cluster.Services.Items[i]
		if len(s.Spec.Selector) > 0 || s.Namespace == "default" && s.Name == "kubernetes" {
			continue
		}
		addresses := b.addresses(s)
		if len(addresses) == 0 {
			continue
		}
		it := b.add(Item{Kind: KindService, Name: s.Name, Namespace: s.Namespace, Detail: strings.Join(addresses, ", ")})
		for _, address := range addresses {
			device := b.device(address)
			it.place(device)
			b.link(it.ID, device, relHostedBy, false)
		}
	}
}

// addresses lists where a Service without a selector points.
func (b *builder) addresses(s *corev1.Service) []string {
	if s.Spec.Type == corev1.ServiceTypeExternalName {
		return []string{s.Spec.ExternalName}
	}
	var out []string
	for _, slice := range b.cluster.Slices.Items {
		if slice.Namespace != s.Namespace || slice.Labels[discoveryv1.LabelServiceName] != s.Name {
			continue
		}
		for _, e := range slice.Endpoints {
			out = append(out, e.Addresses...)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// device returns the machine outside the cluster at an address. The ProviderConfig that reaches the same address names it
// and tells whether it answers. Without one, the only Service that points to it names it.
func (b *builder) device(address string) string {
	if known := b.items[id(KindDevice, "", address)]; known != nil {
		return known.ID
	}
	it := b.add(Item{Kind: KindDevice, Name: address, State: StateUnknown})
	name := b.serviceTo(address)
	for _, p := range b.cluster.Providers {
		if hostOf(p.Endpoint) != address {
			continue
		}
		name = cmp.Or(p.DisplayName, p.Name)
		provider := b.items[id(KindProvider, "", p.Name)]
		switch {
		case b.unreachable[p.Name]:
			it.State, it.Message = StateFailing, provider.Message
		case provider.State != StateUnknown:
			it.State = StateOK // It answers, even if some requests fail.
		}
	}
	if name != "" {
		it.Name, it.Detail = name, address
	}
	return it.ID
}

// serviceTo returns the name of the Service that points to an IP address, or nothing when several do. A host name needs no other.
func (b *builder) serviceTo(address string) string {
	if _, err := netip.ParseAddr(address); err != nil {
		return ""
	}
	name := ""
	for i := range b.cluster.Services.Items {
		s := &b.cluster.Services.Items[i]
		if len(s.Spec.Selector) > 0 || !slices.Contains(b.addresses(s), address) {
			continue
		}
		if name != "" {
			return ""
		}
		name = s.Name
	}
	return strings.TrimSuffix(name, "-service")
}

// targets returns what answers behind a Service: the workloads it selects, or the Service itself when it points outside.
func (b *builder) targets(namespace, name string) []string {
	s := b.services[namespace+"/"+name]
	if s == nil {
		return nil
	}
	if len(s.Spec.Selector) == 0 {
		if external := id(KindService, namespace, name); b.items[external] != nil {
			return []string{external}
		}
		return nil
	}
	selector := labels.SelectorFromSet(s.Spec.Selector)
	var out []string
	for _, w := range b.workloads {
		if w.item.Namespace == namespace && selector.Matches(labels.Set(w.template.Labels)) {
			out = append(out, w.item.ID)
		}
	}
	return out
}

// hostOf returns the host of an address, without its port.
func hostOf(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// endpointPort returns the port of an address, or the one that its scheme implies.
func endpointPort(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return cmp.Or(u.Port(), schemePort(address))
}

// stamp formats a time for the interface, which shows no zero time.
func stamp(t metav1.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

// text reads a string field of an object, or nothing.
func text(u unstructured.Unstructured, path ...string) string {
	v, _, _ := unstructured.NestedString(u.Object, path...)
	return v
}
