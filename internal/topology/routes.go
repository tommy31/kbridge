package topology

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"

	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// serviceName finds a Service named in full in an address, and its port.
var serviceName = regexp.MustCompile(`\b([a-z0-9][a-z0-9-]*)\.([a-z0-9][a-z0-9-]*)\.svc\b[a-z0-9.-]*(?::(\d+))?`)

// addRoutes adds the addresses that the Ingresses serve. Several Ingresses may share one.
func (b *builder) addRoutes() {
	middlewares := map[string]unstructured.Unstructured{}
	for _, m := range b.cluster.Middlewares.Items {
		middlewares[m.GetNamespace()+"-"+m.GetName()+"@kubernetescrd"] = m
	}
	for i := range b.cluster.Ingresses.Items {
		ing := &b.cluster.Ingresses.Items[i]
		entry := b.entry(ing)
		for _, rule := range ing.Spec.Rules {
			// The class is the namespace of the identifier: two entries may serve the same host.
			key := id(KindRoute, entry.Name, cmp.Or(rule.Host, "*"))
			route := b.items[key]
			if route == nil {
				route = &Item{ID: key, Kind: KindRoute, Name: cmp.Or(rule.Host, "*"), Namespace: ing.Namespace, State: StateOK}
				b.items[key] = route
			}
			b.link(key, entry.ID, relEntersBy, false)
			if rule.HTTP != nil {
				b.linkBackends(route, ing.Namespace, rule.HTTP.Paths)
			}
			b.linkGuards(route, ing, middlewares)
			b.addTarget(route, entry.ID, ing, rule)
		}
	}
	b.useHealthPaths()
	for i, t := range b.routes {
		b.routes[i].Login = slices.ContainsFunc(b.needs[t.Route], func(e Edge) bool { return e.Relation == relLoginBy })
	}
}

// entry adds the class of an Ingress and the workload that serves it.
func (b *builder) entry(ing *networkingv1.Ingress) *Item {
	class := ing.Annotations["kubernetes.io/ingress.class"]
	if ing.Spec.IngressClassName != nil {
		class = *ing.Spec.IngressClassName
	}
	class = cmp.Or(class, "default")
	if known := b.items[id(KindEntry, "", class)]; known != nil {
		return known
	}
	it := b.add(Item{Kind: KindEntry, Name: class})
	for _, controller := range b.controllers(class, ing) {
		b.link(it.ID, controller, relServedBy, false)
	}
	return it
}

// controllers finds the workload that serves a class: the one behind the load balancer address that the Ingress reports,
// or else the one whose arguments name the class.
func (b *builder) controllers(class string, ing *networkingv1.Ingress) []string {
	for _, address := range ing.Status.LoadBalancer.Ingress {
		for _, s := range b.cluster.Services.Items {
			for _, lb := range s.Status.LoadBalancer.Ingress {
				if address.IP != "" && lb.IP == address.IP && len(s.Spec.Selector) > 0 {
					return b.targets(s.Namespace, s.Name)
				}
			}
		}
	}
	argument := regexp.MustCompile(`(?i)ingress-?class(-by-name)?=` + regexp.QuoteMeta(class) + `$`)
	var out []string
	for _, w := range b.workloads {
		for _, c := range w.template.Spec.Containers {
			if slices.ContainsFunc(c.Args, argument.MatchString) {
				out = append(out, w.item.ID)
			}
		}
	}
	return out
}

// linkBackends links a route to what answers behind it.
func (b *builder) linkBackends(route *Item, namespace string, paths []networkingv1.HTTPIngressPath) {
	for _, p := range paths {
		if p.Backend.Service == nil {
			continue
		}
		port := p.Backend.Service.Port.Name
		if number := p.Backend.Service.Port.Number; number != 0 {
			port = strconv.Itoa(int(number))
		}
		targets := b.connect(route.ID, namespace, p.Backend.Service.Name, port, relServedBy, false)
		if len(targets) == 0 {
			b.checkEndpoints(route, namespace, p.Backend.Service.Name)
		}
		for _, target := range targets {
			for _, place := range b.items[target].Places {
				route.place(place)
			}
		}
	}
}

// checkEndpoints judges a route whose Service leads to no known workload: bare pods, or a kind that the map does not read,
// may still answer.
func (b *builder) checkEndpoints(route *Item, namespace, service string) {
	if b.cluster.Unread["services"] || b.cluster.Unread["endpointslices.discovery.k8s.io"] {
		route.State = StateUnknown
		return
	}
	for _, slice := range b.cluster.Slices.Items {
		if slice.Namespace != namespace || slice.Labels[discoveryv1.LabelServiceName] != service {
			continue
		}
		for _, e := range slice.Endpoints {
			if e.Conditions.Ready == nil || *e.Conditions.Ready {
				return
			}
		}
	}
	route.State, route.Message = StateFailing, "no endpoint for Service "+service
}

// linkGuards links a route to what checks its requests. Without its login service a route refuses everyone; what a plugin
// calls may be cached, so its loss breaks nothing for sure.
func (b *builder) linkGuards(route *Item, ing *networkingv1.Ingress, middlewares map[string]unstructured.Unstructured) {
	b.guard(route, ing.Annotations["nginx.ingress.kubernetes.io/auth-url"], relLoginBy, false)
	for name := range strings.SplitSeq(ing.Annotations["traefik.ingress.kubernetes.io/router.middlewares"], ",") {
		m, ok := middlewares[strings.TrimSpace(name)]
		if !ok {
			continue
		}
		b.guard(route, text(m, "spec", "forwardAuth", "address"), relLoginBy, false)
		plugins, _, _ := unstructured.NestedMap(m.Object, "spec", "plugin")
		for _, plugin := range plugins {
			settings, _ := plugin.(map[string]any)
			for _, value := range settings {
				if address, ok := value.(string); ok {
					b.guard(route, address, relFilteredBy, true)
				}
			}
		}
	}
}

// guard links a route to the Service that an address names.
func (b *builder) guard(route *Item, address, relation string, soft bool) {
	if m := serviceName.FindStringSubmatch(address); m != nil {
		b.connect(route.ID, m[2], m[1], cmp.Or(m[3], schemePort(address)), relation, soft)
	}
}
