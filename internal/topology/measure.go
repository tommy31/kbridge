package topology

import (
	"cmp"
	"net"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"

	"kbridge/internal/api"
)

// Target is one route to measure.
type Target struct {
	// Route identifies the item.
	Route string
	URL   string
	// Via lists addresses of the ingress controller, for when the name of the route does not lead to it from here.
	Via []string
	// Login reports that a login service answers first.
	Login bool
}

// Probe is what a route answered.
type Probe struct {
	// Down reports that the route gave an error of a server, or nothing.
	Down bool `json:"down,omitempty"`
	// Login reports that only the login answered: the application behind it is not measured.
	Login  bool   `json:"login,omitempty"`
	Answer string `json:"answer"`
	Millis int64  `json:"millis"`
	At     string `json:"at"`
	Since  string `json:"since,omitempty"`
}

// addTarget records how to measure a route. A wildcard has no address to ask.
func (b *builder) addTarget(route *Item, entry string, ing *networkingv1.Ingress, rule networkingv1.IngressRule) {
	chosen := ing.Annotations[api.AnnotationProbe]
	if rule.Host == "" || strings.Contains(rule.Host, "*") || chosen == "false" {
		return
	}
	scheme, port := "http", int32(80)
	for _, t := range ing.Spec.TLS {
		if slices.ContainsFunc(t.Hosts, func(h string) bool { return covers(h, rule.Host) }) {
			scheme, port = "https", 443
		}
	}
	path := "/"
	if rule.HTTP != nil && len(rule.HTTP.Paths) > 0 {
		path = cmp.Or(rule.HTTP.Paths[0].Path, "/")
		if slices.ContainsFunc(rule.HTTP.Paths, func(p networkingv1.HTTPIngressPath) bool { return p.Path == "" || p.Path == "/" }) {
			path = "/"
		}
	}
	if strings.HasPrefix(chosen, "/") {
		path = chosen
	}
	target := Target{Route: route.ID, URL: scheme + "://" + rule.Host + path, Via: b.controllerAddresses(entry, port)}
	b.chosen[route.ID] = b.chosen[route.ID] || path == chosen
	i := slices.IndexFunc(b.routes, func(t Target) bool { return t.Route == route.ID })
	switch {
	case i < 0:
		b.routes = append(b.routes, target)
	case path == chosen, path == "/" && !b.chosen[route.ID]: // Several Ingresses may share a host: its root tells the most.
		b.routes[i] = target
	}
}

// useHealthPaths asks each route the page that its workload already gives to the kubelet, rather than its root: it is made to be
// asked often. The path of the Ingress annotation comes first, and a route that does not serve the root may not serve the page.
func (b *builder) useHealthPaths() {
	for i, t := range b.routes {
		if b.chosen[t.Route] || !strings.HasSuffix(t.URL, "/") || strings.Count(t.URL, "/") != 3 {
			continue
		}
		for _, w := range b.workloads {
			ports := b.ports[[3]string{t.Route, w.item.ID, relServedBy}]
			if path := w.healthPath(ports); path != "" {
				b.routes[i].URL = strings.TrimSuffix(t.URL, "/") + path
				break
			}
		}
	}
}

// healthPath returns the page of the HTTP probe on one of the ports. Readiness comes first: it tells whether the workload can
// serve, and liveness only whether a restart would help.
func (w *workload) healthPath(ports []string) string {
	probes := func(c corev1.Container) []*corev1.Probe { return []*corev1.Probe{c.ReadinessProbe, c.LivenessProbe} }
	for kind := range 2 {
		for _, c := range w.template.Spec.Containers {
			p := probes(c)[kind]
			if p == nil || p.HTTPGet == nil {
				continue
			}
			number := p.HTTPGet.Port.String()
			for _, declared := range c.Ports {
				if declared.Name == number {
					number = strconv.Itoa(int(declared.ContainerPort))
				}
			}
			if slices.Contains(ports, number) && strings.HasPrefix(p.HTTPGet.Path, "/") {
				return p.HTTPGet.Path
			}
		}
	}
	return ""
}

// covers reports whether a name of a certificate is good for a host.
func covers(name, host string) bool {
	_, domain, _ := strings.Cut(host, ".")
	return name == host || name == "*."+domain
}

// controllerAddresses lists where the workload behind an ingress class listens for a port: its load balancer, its node port,
// then its address inside the cluster.
func (b *builder) controllerAddresses(entry string, port int32) []string {
	var balanced, nodes, inside []string
	at := func(host string, port int32) string { return net.JoinHostPort(host, strconv.Itoa(int(port))) }
	for i := range b.cluster.Services.Items {
		s := &b.cluster.Services.Items[i]
		serves := slices.ContainsFunc(b.needs[entry], func(e Edge) bool { return slices.Contains(b.targets(s.Namespace, s.Name), e.To) })
		if !serves {
			continue
		}
		for _, p := range s.Spec.Ports {
			if p.Port != port || p.Protocol == corev1.ProtocolUDP {
				continue
			}
			for _, lb := range s.Status.LoadBalancer.Ingress {
				if lb.IP != "" {
					balanced = append(balanced, at(lb.IP, port))
				}
			}
			if node := b.readyNode(); p.NodePort != 0 && node != "" {
				nodes = append(nodes, at(node, p.NodePort))
			}
			if s.Spec.ClusterIP != "" && s.Spec.ClusterIP != corev1.ClusterIPNone {
				inside = append(inside, at(s.Spec.ClusterIP, port))
			}
		}
	}
	return slices.Concat(balanced, nodes, inside)
}

// readyNode returns the address of a node that works.
func (b *builder) readyNode() string {
	for _, n := range b.cluster.Nodes.Items {
		if b.items[id(KindNode, "", n.Name)].State == StateFailing {
			continue
		}
		for _, a := range n.Status.Addresses {
			if a.Type == corev1.NodeInternalIP {
				return a.Address
			}
		}
	}
	return ""
}

// stopped reports whether what serves a route is stopped on purpose.
func (b *builder) stopped(route string) bool {
	return slices.ContainsFunc(b.needs[route], func(e Edge) bool { return e.Relation == relServedBy && b.items[e.To].State == StateIdle })
}

// apply writes the measures on the routes. What a route answers says more than what the cluster declares about it.
func (b *builder) apply(probes map[string]Probe) {
	for key, p := range probes {
		it := b.items[key]
		if it == nil {
			continue
		}
		it.Probe = &p
		switch {
		case p.Down && b.stopped(key):
			it.State, it.Message = StateIdle, "scaled to zero"
		case p.Down:
			it.State, it.Message, it.Since = StateFailing, p.Answer, p.Since
		case !p.Login:
			it.State, it.Message = StateOK, ""
		}
	}
}
