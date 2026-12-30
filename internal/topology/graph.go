package topology

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

// An item is in one of these states.
const (
	StateOK       = "ok"
	StateDegraded = "degraded"
	StateFailing  = "failing"
	// StateIdle is stopped on purpose, such as a Deployment scaled to zero.
	StateIdle = "idle"
	// StateUnknown is a thing that nothing observes, such as a device that no ProviderConfig reaches.
	StateUnknown = "unknown"
	// StateDrifted, StateUnsynced, StatePending and StateDeleting tell about the sync of a managed resource, not about an outage.
	StateDrifted  = "drifted"
	StateUnsynced = "unsynced"
	StatePending  = "pending"
	StateDeleting = "deleting"
)

// The kinds of items that are not Kubernetes workloads.
const (
	KindRoute    = "Route"    // An address that an Ingress serves.
	KindEntry    = "Entry"    // An ingress class.
	KindService  = "Service"  // A Service that points outside the cluster.
	KindDevice   = "Device"   // A machine outside the cluster.
	KindVolume   = "Volume"   // A PersistentVolumeClaim.
	KindStorage  = "Storage"  // What volumes are made on.
	KindNode     = "Node"     // A node of the cluster.
	KindVM       = "VM"       // A virtual machine that kbridge manages.
	KindMachine  = "Machine"  // What nodes and virtual machines run on.
	KindProvider = "Provider" // A ProviderConfig.
	KindResource = "Resource" // Any other resource that kbridge manages.
)

// Ref names a resource that kbridge manages.
type Ref struct {
	Group     string `json:"group"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// Item is one thing on the map.
type Item struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace,omitempty"`
	// Stack names what a workload is deployed with.
	Stack string `json:"stack,omitempty"`
	// System names the storage that an item is a part of.
	System  string `json:"system,omitempty"`
	Detail  string `json:"detail,omitempty"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	Since   string `json:"since,omitempty"`
	// Places lists the machines or devices that hold the item.
	Places []string `json:"places,omitempty"`
	// Causes lists the broken items that explain why this one is broken, or may not work although it looks healthy.
	Causes  []string `json:"causes,omitempty"`
	Managed *Ref     `json:"managed,omitempty"`
	Ports   []Port   `json:"ports,omitempty"`
	Probe   *Probe   `json:"probe,omitempty"`
	// Unchecked reports a workload without a readiness probe: its pods are ready as soon as they start.
	Unchecked bool `json:"unchecked,omitempty"`
	// Missing lists the declared dependencies that lead to nothing.
	Missing []string `json:"missing,omitempty"`
}

// Edge says that From needs To. A soft edge explains an outage of From, and does not make one: a workload survives
// the loss of a node when it has replicas elsewhere.
type Edge struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Relation string `json:"relation"`
	Soft     bool   `json:"soft,omitempty"`
	// Port lists the ports of To that From uses, when they are known. It is only set on a finished map.
	Port string `json:"port,omitempty"`
}

// Incident is one outage: a broken item that no other explains, and what it reaches.
type Incident struct {
	Item     string   `json:"item"`
	Affected []string `json:"affected"`
}

// Graph is the whole map.
type Graph struct {
	Items     []*Item    `json:"items"`
	Edges     []Edge     `json:"edges"`
	Incidents []Incident `json:"incidents"`
}

// graph is a map being drawn.
type graph struct {
	items map[string]*Item
	edges map[Edge]bool
	needs map[string][]Edge
	// ports gives the ports of each edge, by both ends and relation.
	ports map[[3]string][]string
}

func newGraph() *graph {
	return &graph{items: map[string]*Item{}, edges: map[Edge]bool{}, needs: map[string][]Edge{}, ports: map[[3]string][]string{}}
}

// add puts an item on the map once; its first description wins.
func (g *graph) add(it Item) *Item {
	it.ID = id(it.Kind, it.Namespace, it.Name)
	if known := g.items[it.ID]; known != nil {
		return known
	}
	if it.State == "" {
		it.State = StateOK
	}
	g.items[it.ID] = &it
	return &it
}

// id identifies an item; a cluster-wide one has no namespace.
func id(kind, namespace, name string) string {
	return kind + "/" + namespace + "/" + name
}

// link says that an item needs another. An item that needs itself says nothing.
func (g *graph) link(from, to, relation string, soft bool) {
	e := Edge{From: from, To: to, Relation: relation, Soft: soft}
	if from == to || g.items[from] == nil || g.items[to] == nil || g.edges[e] {
		return
	}
	g.edges[e] = true
	g.needs[from] = append(g.needs[from], e)
}

// carry records a port that a link uses, if it is known.
func (g *graph) carry(from, to, relation, port string) {
	key := [3]string{from, to, relation}
	if port != "" && !slices.Contains(g.ports[key], port) {
		g.ports[key] = append(g.ports[key], port)
	}
}

// place records the machine that holds an item.
func (it *Item) place(machine string) {
	if machine != "" && !slices.Contains(it.Places, machine) {
		it.Places = append(it.Places, machine)
		slices.Sort(it.Places)
	}
}

// broken reports whether the item itself has a problem.
func (it *Item) broken() bool { return it.State == StateFailing || it.State == StateDegraded }

// finish explains the outages and returns the map in a stable order.
func (g *graph) finish() Graph {
	keys := slices.Sorted(maps.Keys(g.items))
	out := Graph{Items: make([]*Item, 0, len(keys)), Edges: slices.SortedFunc(maps.Keys(g.edges), compareEdges), Incidents: []Incident{}}
	for i, e := range out.Edges {
		ports := g.ports[[3]string{e.From, e.To, e.Relation}]
		slices.SortFunc(ports, func(a, b string) int { return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b)) })
		out.Edges[i].Port = strings.Join(ports, ", ")
	}
	reach := make(map[string]map[string]bool, len(keys))
	for _, key := range keys {
		out.Items = append(out.Items, g.items[key])
		reach[key] = g.reach(key)
	}
	affected := map[string][]string{}
	for _, key := range keys {
		for cause := range reach[key] {
			if cause != key && isRoot(cause, reach) {
				g.items[key].Causes = append(g.items[key].Causes, cause)
				affected[cause] = append(affected[cause], key)
			}
		}
		slices.Sort(g.items[key].Causes)
	}
	for _, key := range keys {
		if g.items[key].broken() && isRoot(key, reach) {
			out.Incidents = append(out.Incidents, Incident{Item: key, Affected: append([]string{}, affected[key]...)})
		}
	}
	slices.SortStableFunc(out.Incidents, func(a, b Incident) int {
		return cmp.Or(cmp.Compare(severity(g.items[b.Item]), severity(g.items[a.Item])), cmp.Compare(len(b.Affected), len(a.Affected)))
	})
	return out
}

// reach returns the broken items that an item meets by following what it needs. A degraded item still works, so it
// breaks nothing that needs it; a soft need only matters to an item that is broken.
func (g *graph) reach(start string) map[string]bool {
	met, seen, queue := map[string]bool{}, map[string]bool{start: true}, []string{start}
	for len(queue) > 0 {
		key := queue[0]
		queue = queue[1:]
		for _, e := range g.needs[key] {
			// What manages an item never explains its outage: it is often reached through that same item.
			if seen[e.To] || e.Relation == relManagedBy || e.Soft && !g.items[key].broken() || g.items[e.To].State == StateDegraded {
				continue
			}
			seen[e.To] = true
			queue = append(queue, e.To)
			if g.items[e.To].broken() {
				met[e.To] = true
			}
		}
	}
	return met
}

// isRoot reports whether nothing else explains a broken item. Items that need each other count as one outage, under
// the first of them.
func isRoot(key string, reach map[string]map[string]bool) bool {
	for other := range reach[key] {
		if !reach[other][key] || other < key {
			return false
		}
	}
	return true
}

func compareEdges(a, b Edge) int {
	return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To), cmp.Compare(a.Relation, b.Relation))
}

func severity(it *Item) int {
	if it.State == StateFailing {
		return 2
	}
	return 1
}
