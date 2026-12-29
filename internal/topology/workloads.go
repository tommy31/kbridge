package topology

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// workload is a set of identical pods.
type workload struct {
	item     *Item
	meta     metav1.ObjectMeta
	template corev1.PodTemplateSpec
	pods     []*corev1.Pod
}

// addWorkloads adds the workloads and the nodes that their pods run on.
func (b *builder) addWorkloads() {
	c := b.cluster
	for i := range c.Deployments.Items {
		d := &c.Deployments.Items[i]
		b.addWorkload("Deployment", d.ObjectMeta, d.Spec.Template, replicas(d.Spec.Replicas), d.Status.ReadyReplicas)
	}
	for i := range c.StatefulSets.Items {
		s := &c.StatefulSets.Items[i]
		b.addWorkload("StatefulSet", s.ObjectMeta, s.Spec.Template, replicas(s.Spec.Replicas), s.Status.ReadyReplicas)
	}
	for i := range c.DaemonSets.Items {
		d := &c.DaemonSets.Items[i]
		b.addWorkload("DaemonSet", d.ObjectMeta, d.Spec.Template, d.Status.DesiredNumberScheduled, d.Status.NumberReady)
	}
	owners := map[string]*workload{}
	for _, w := range b.workloads {
		owners[w.item.ID] = w
	}
	for i := range c.Pods.Items {
		p := &c.Pods.Items[i]
		w := owners[ownerID(p)]
		if w == nil {
			continue
		}
		w.pods = append(w.pods, p)
		if p.Spec.NodeName != "" {
			w.item.place(b.machineOf[p.Spec.NodeName])
			b.link(w.item.ID, id(KindNode, "", p.Spec.NodeName), relRunsOn, true)
		}
	}
	for _, w := range b.workloads {
		if !b.cluster.Unread["pods"] {
			w.explain()
		}
	}
}

func (b *builder) addWorkload(kind string, meta metav1.ObjectMeta, template corev1.PodTemplateSpec, want, ready int32) {
	it := Item{Kind: kind, Name: meta.Name, Namespace: meta.Namespace, Detail: fmt.Sprintf("%d/%d ready", ready, want)}
	it.Unchecked = !slices.ContainsFunc(template.Spec.Containers, func(c corev1.Container) bool { return c.ReadinessProbe != nil })
	switch {
	case want == 0:
		it.State, it.Detail = StateIdle, "scaled to zero"
	case ready == 0:
		it.State = StateFailing
	case ready < want:
		it.State = StateDegraded
	}
	b.workloads = append(b.workloads, &workload{item: b.add(it), meta: meta, template: template})
}

// replicas returns the wanted count, which is one by default.
func replicas(n *int32) int32 {
	if n == nil {
		return 1
	}
	return *n
}

// ownerID returns the workload that a pod belongs to. A ReplicaSet is named after its Deployment and the hash of the template.
func ownerID(p *corev1.Pod) string {
	if len(p.OwnerReferences) == 0 {
		return ""
	}
	o := p.OwnerReferences[0]
	if o.Kind == "ReplicaSet" {
		return id("Deployment", p.Namespace, strings.TrimSuffix(o.Name, "-"+p.Labels["pod-template-hash"]))
	}
	return id(o.Kind, p.Namespace, o.Name)
}

// explain takes the message of a broken workload from the pod that has been waiting for the longest time.
func (w *workload) explain() {
	if !w.item.broken() {
		return
	}
	w.item.Message = "no pod created"
	for _, p := range w.pods {
		message, since := podProblem(p)
		if message == "" || w.item.Since != "" && since >= w.item.Since {
			continue
		}
		w.item.Message, w.item.Since = message, since
	}
}

// podProblem says why a pod is not ready, and since when; a ready pod has no problem.
func podProblem(p *corev1.Pod) (message, since string) {
	message, since = "starting", stamp(p.CreationTimestamp)
	for _, c := range p.Status.Conditions {
		switch {
		case c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue:
			return "", ""
		case c.Type == corev1.PodReady:
			since = stamp(c.LastTransitionTime)
		case c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse:
			return "unschedulable: " + c.Message, stamp(c.LastTransitionTime)
		}
	}
	for _, s := range slices.Concat(p.Status.InitContainerStatuses, p.Status.ContainerStatuses) {
		switch {
		case s.State.Waiting != nil && s.State.Waiting.Reason != "ContainerCreating" && s.State.Waiting.Reason != "PodInitializing":
			return strings.TrimSuffix(s.State.Waiting.Reason+": "+s.State.Waiting.Message, ": "), since
		case s.State.Running != nil && !s.Ready:
			message = "container " + s.Name + " is not ready"
		}
	}
	return message, since
}

// addVolumes adds the claims that the workloads mount, and what they are made on.
func (b *builder) addVolumes() {
	claims := map[string]*corev1.PersistentVolumeClaim{}
	for i := range b.cluster.Claims.Items {
		c := &b.cluster.Claims.Items[i]
		claims[c.Namespace+"/"+c.Name] = c
	}
	volumes := map[string]*corev1.PersistentVolume{}
	for i := range b.cluster.Volumes.Items {
		volumes[b.cluster.Volumes.Items[i].Name] = &b.cluster.Volumes.Items[i]
	}
	longhorn := b.longhornStates()
	for _, w := range b.workloads {
		mounts := slices.Clone(w.template.Spec.Volumes)
		for _, p := range w.pods {
			mounts = append(mounts, p.Spec.Volumes...) // A StatefulSet names its claims after each pod.
		}
		for _, m := range mounts {
			switch {
			case m.NFS != nil:
				b.link(w.item.ID, b.nfs(m.NFS.Server, m.NFS.Path), relMounts, false)
			case m.PersistentVolumeClaim != nil:
				name := m.PersistentVolumeClaim.ClaimName
				b.link(w.item.ID, b.volume(w.item.Namespace, name, claims[w.item.Namespace+"/"+name], volumes, longhorn), relMounts, false)
			}
		}
	}
}

// volume adds a claim, and its storage, which for Longhorn is on each node that holds a replica.
func (b *builder) volume(namespace, name string, claim *corev1.PersistentVolumeClaim, volumes map[string]*corev1.PersistentVolume, longhorn map[string]longhornVolume) string {
	it := Item{Kind: KindVolume, Name: name, Namespace: namespace}
	if known := b.items[id(KindVolume, namespace, name)]; known != nil {
		return known.ID
	}
	switch {
	case claim == nil && b.cluster.Unread["persistentvolumeclaims"]:
		it.State = StateUnknown
		return b.add(it).ID
	case claim == nil:
		it.State, it.Message = StateFailing, "claim not found"
		return b.add(it).ID
	case claim.Status.Phase != corev1.ClaimBound:
		it.State, it.Message, it.Since = StateFailing, "claim "+strings.ToLower(string(claim.Status.Phase)), stamp(claim.CreationTimestamp)
		return b.add(it).ID
	}
	size := claim.Status.Capacity[corev1.ResourceStorage]
	it.Detail = size.String()
	pv := volumes[claim.Spec.VolumeName]
	if pv == nil {
		return b.add(it).ID
	}
	if pv.Spec.NFS != nil {
		added := b.add(it).ID
		b.link(added, b.nfs(pv.Spec.NFS.Server, pv.Spec.NFS.Path), relStores, false)
		return added
	}
	state := longhornVolume{}
	storage := cmp.Or(pv.Spec.StorageClassName, "local")
	if pv.Spec.CSI != nil {
		storage = pv.Spec.CSI.Driver
		if storage == "driver.longhorn.io" {
			state, storage = longhorn[pv.Spec.CSI.VolumeHandle], "Longhorn"
		}
	}
	it.State, it.Message = state.state, state.message
	added := b.add(it).ID
	for _, node := range state.nodes {
		b.link(added, b.longhornOn(node), relReplicaOn, true)
	}
	if len(state.nodes) == 0 {
		b.link(added, b.add(Item{Kind: KindStorage, Name: storage}).ID, relStores, false)
	}
	return added
}

// longhornOn adds the part of Longhorn that one node holds: a volume survives its loss when it has a replica elsewhere.
func (b *builder) longhornOn(node string) string {
	count := 0
	for _, r := range b.cluster.Replicas.Items {
		if text(r, "spec", "nodeID") == node {
			count++
		}
	}
	it := Item{Kind: KindStorage, Name: "Longhorn " + node, System: "Longhorn", Detail: fmt.Sprintf("%d replicas", count)}
	if count == 1 {
		it.Detail = "1 replica"
	}
	host := b.items[id(KindNode, "", node)]
	if host == nil || host.State == StateFailing {
		it.State, it.Message = StateFailing, "node not ready"
	}
	added := b.add(it)
	added.place(b.machineOf[node])
	b.link(added.ID, id(KindNode, "", node), relRunsOn, false)
	return added.ID
}

// nfs returns what holds a directory of an NFS server: the resource that kbridge manages there, or else the server as a whole.
func (b *builder) nfs(server, directory string) string {
	device := b.device(server)
	if share := b.share(server, directory); share != "" {
		return share
	}
	storage := b.add(Item{Kind: KindStorage, Name: "NFS " + server})
	storage.place(device)
	b.link(storage.ID, device, relHostedBy, false)
	return storage.ID
}

// longhornVolume is the health of a Longhorn volume.
type longhornVolume struct {
	state, message string
	nodes          []string
}

// longhornStates reads the health of the Longhorn volumes, by volume name. A detached volume has none to report.
func (b *builder) longhornStates() map[string]longhornVolume {
	out := map[string]longhornVolume{}
	for _, v := range b.cluster.Longhorn.Items {
		var state longhornVolume
		switch text(v, "status", "robustness") {
		case "degraded":
			state.state, state.message = StateDegraded, "replica missing"
		case "faulted":
			state.state, state.message = StateFailing, "no healthy replica"
		}
		out[v.GetName()] = state
	}
	for _, r := range b.cluster.Replicas.Items {
		name, node := text(r, "spec", "volumeName"), text(r, "spec", "nodeID")
		if state, ok := out[name]; ok && node != "" {
			state.nodes = append(state.nodes, node)
			out[name] = state
		}
	}
	return out
}

// A value names a Service in full, as "service.namespace.svc", or in the same namespace, as the host of an address.
var (
	fullName  = regexp.MustCompile(`\b([a-z0-9][a-z0-9-]*)\.([a-z0-9][a-z0-9-]*)(?:\.svc\b[a-z0-9.-]*(?::(\d+))?|:(\d+)?|/|$)`)
	shortName = regexp.MustCompile(`^([a-z0-9+]+://)?(?:[^@/]*@)?([a-z0-9][a-z0-9-]*)(?::(\d+))?(?:/.*)?$`)
	// Without a scheme or a port, only the name of the variable tells a host from a user or a database.
	hostVariable = regexp.MustCompile(`(?i)HOST|SERVER|ADDR|ENDPOINT|URL`)
)

// linkWorkloads links the workloads to what they use: the Services that their variables and arguments name.
func (b *builder) linkWorkloads() {
	for _, w := range b.workloads {
		for _, c := range slices.Concat(w.template.Spec.InitContainers, w.template.Spec.Containers) {
			for _, e := range c.Env {
				b.linkValue(w, e.Value, hostVariable.MatchString(e.Name))
			}
			for _, arg := range slices.Concat(c.Command, c.Args) {
				if _, value, ok := strings.Cut(arg, "="); ok {
					arg = value
				}
				b.linkValue(w, arg, false)
			}
		}
	}
}

// linkValue links a workload to the Services that a value names.
func (b *builder) linkValue(w *workload, value string, isHost bool) {
	for _, m := range fullName.FindAllStringSubmatch(value, -1) {
		b.connect(w.item.ID, m[2], m[1], cmp.Or(m[3], m[4], schemePort(value)), relUses, false)
	}
	if m := shortName.FindStringSubmatch(value); m != nil && (isHost || m[1] != "" || m[3] != "") {
		b.connect(w.item.ID, w.item.Namespace, m[2], cmp.Or(m[3], schemePort(value)), relUses, false)
	}
}
