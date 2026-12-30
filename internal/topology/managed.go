package topology

import (
	"net/netip"
	"path"
	"strings"
)

// vmKind is the kind of the virtual machines, which the map draws as what the nodes run on.
const vmKind = "VirtualMachine"

// addManaged adds the resources that kbridge manages, whatever their kind. The virtual machines are already there.
func (b *builder) addManaged() {
	for _, m := range b.cluster.Managed {
		if m.Ref.Kind == vmKind {
			continue
		}
		ref := m.Ref
		key := managedID(ref)
		b.items[key] = &Item{ID: key, Kind: KindResource, Name: ref.Name, Namespace: ref.Namespace, Detail: ref.Kind, State: syncState(m), Message: m.Message, Managed: &ref}
		b.managed = append(b.managed, managedItem{Managed: m, item: b.items[key]})
	}
}

// managedID identifies the item of a managed resource. Two providers may have a kind of the same name.
func managedID(ref Ref) string {
	if ref.Kind == vmKind {
		return id(KindVM, ref.Namespace, ref.Name)
	}
	return id(KindResource, ref.Namespace, ref.Kind+"."+ref.Group+"/"+ref.Name)
}

// managedItem is a managed resource on the map.
type managedItem struct {
	Managed
	item *Item
}

// syncState is the state of a managed resource. None is an outage: the ProviderConfig reports the ones that cannot be synced.
func syncState(m Managed) string {
	if m.State == "" {
		return StateOK
	}
	return m.State
}

// linkManaged links each managed resource to its ProviderConfig and to what holds it: the host that its status names, or what
// answers behind the endpoint. The API of a hypervisor is only a way to it: what it manages keeps running without it.
func (b *builder) linkManaged() {
	hypervisor := map[string]bool{}
	for _, m := range b.cluster.Managed {
		if m.Ref.Kind == vmKind {
			hypervisor[m.ProviderConfig] = true
		}
	}
	for _, m := range b.managed {
		b.link(m.item.ID, id(KindProvider, "", m.ProviderConfig), relManagedBy, true)
		node, _ := m.Observed["node"].(string)
		if machine := id(KindMachine, "", node); b.items[machine] != nil {
			m.item.place(machine)
			b.link(m.item.ID, machine, relHostedBy, false)
			continue
		}
		if hypervisor[m.ProviderConfig] {
			continue
		}
		for _, target := range b.endpoints[m.ProviderConfig] {
			b.link(m.item.ID, target, relHostedBy, false)
			if b.items[target].Kind == KindDevice {
				m.item.place(target)
			}
		}
	}
	b.linkRecords()
}

// linkRecords links the routes to the DNS records that name them.
func (b *builder) linkRecords() {
	for _, m := range b.managed {
		name, _ := m.Observed["name"].(string)
		if m.Ref.Kind != "Record" || name == "" {
			continue
		}
		for _, it := range b.items {
			if it.Kind == KindRoute && strings.EqualFold(it.Name, name) {
				b.link(it.ID, m.item.ID, relResolvedBy, true)
			}
		}
	}
}

// linkProviders finds what each endpoint leads to: a device, a route of the cluster, or a Service.
func (b *builder) linkProviders() {
	for _, p := range b.cluster.Providers {
		from, host := id(KindProvider, "", p.Name), hostOf(p.Endpoint)
		var targets []string
		if _, err := netip.ParseAddr(host); err == nil || b.items[id(KindDevice, "", host)] != nil {
			targets = append(targets, b.device(host))
		}
		for _, it := range b.items {
			if it.Kind == KindRoute && it.Name == host {
				targets = append(targets, it.ID)
			}
		}
		for _, target := range targets {
			b.link(from, target, relReachedBy, false)
			b.carry(from, target, relReachedBy, endpointPort(p.Endpoint))
		}
		if m := serviceName.FindStringSubmatch(p.Endpoint); m != nil {
			targets = append(targets, b.connect(from, m[2], m[1], endpointPort(p.Endpoint), relReachedBy, false)...)
		}
		b.endpoints[p.Name] = targets
	}
}

// share finds the managed resource that holds a directory of an NFS server: the closest one that contains it, whether it
// reports its path or is a dataset of TrueNAS, which is mounted under /mnt.
func (b *builder) share(server, directory string) string {
	best, found := "", ""
	for _, m := range b.managed {
		root, _ := m.Observed["path"].(string)
		if root == "" && m.Ref.Kind == "Dataset" && m.ExternalName != "" {
			root = "/mnt/" + m.ExternalName
		}
		root = path.Clean(root)
		if !strings.HasPrefix(root, "/") || len(root) <= len(best) || !strings.HasPrefix(path.Clean(directory)+"/", root+"/") || !b.reaches(m.ProviderConfig, server) {
			continue
		}
		best, found = root, m.item.ID
	}
	return found
}

// reaches reports whether the endpoint of a ProviderConfig is on a server.
func (b *builder) reaches(config, server string) bool {
	for _, p := range b.cluster.Providers {
		if p.Name == config {
			return hostOf(p.Endpoint) == server
		}
	}
	return false
}
