package topology

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"kbridge/internal/api"
)

// linkDeclared links the items to what their annotation names. On a Service, the annotation is about the workloads behind it,
// and on an Ingress about its routes.
func (b *builder) linkDeclared() {
	for _, w := range b.workloads {
		b.declare(w.item.ID, w.item.Namespace, cmp.Or(w.meta.Annotations[api.AnnotationDependsOn], w.template.Annotations[api.AnnotationDependsOn]))
	}
	for i := range b.cluster.Services.Items {
		s := &b.cluster.Services.Items[i]
		for _, target := range b.targets(s.Namespace, s.Name) {
			b.declare(target, s.Namespace, s.Annotations[api.AnnotationDependsOn])
		}
	}
	for i := range b.cluster.Ingresses.Items {
		ing := &b.cluster.Ingresses.Items[i]
		for _, rule := range ing.Spec.Rules {
			b.declare(id(KindRoute, b.entry(ing).Name, cmp.Or(rule.Host, "*")), ing.Namespace, ing.Annotations[api.AnnotationDependsOn])
		}
	}
	for i := range b.cluster.Claims.Items {
		c := &b.cluster.Claims.Items[i]
		b.declare(id(KindVolume, c.Namespace, c.Name), c.Namespace, c.Annotations[api.AnnotationDependsOn])
	}
	for _, m := range b.cluster.Managed {
		b.declare(managedID(m.Ref), m.Ref.Namespace, m.DependsOn)
	}
}

// declare links an item to each name of a list, and records the names that lead to nothing.
func (b *builder) declare(from, namespace, list string) {
	it := b.items[from]
	if it == nil {
		return // A claim that nothing mounts is not on the map.
	}
	for _, entry := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
		full, port, _ := strings.Cut(entry, ":")
		space, name, ok := strings.Cut(full, "/")
		if !ok {
			space, name = namespace, full
		}
		// What cannot be read may well exist.
		if !b.declareOne(from, space, name, port) && len(b.cluster.Unread) == 0 && !slices.Contains(it.Missing, entry) {
			it.Missing = append(it.Missing, entry)
		}
	}
}

// declareOne links an item to what has a name: a workload, or else a Service, a managed resource, a volume or a route.
func (b *builder) declareOne(from, namespace, name, port string) bool {
	var found []string
	for _, w := range b.workloads {
		if w.item.Namespace == namespace && w.item.Name == name {
			found = append(found, w.item.ID)
		}
	}
	if len(found) == 0 && len(b.connect(from, namespace, name, port, relUses, false)) > 0 {
		return true
	}
	if len(found) == 0 {
		for _, m := range b.cluster.Managed {
			if m.Ref.Namespace == namespace && m.Ref.Name == name {
				found = append(found, managedID(m.Ref))
			}
		}
	}
	if volume := id(KindVolume, namespace, name); len(found) == 0 && b.items[volume] != nil {
		found = append(found, volume)
	}
	if len(found) == 0 {
		for key, it := range b.items {
			if it.Kind == KindRoute && it.Name == name {
				found = append(found, key)
			}
		}
	}
	for _, target := range found {
		b.link(from, target, relUses, false)
		b.carry(from, target, relUses, b.items[target].port(port))
	}
	return len(found) > 0
}
