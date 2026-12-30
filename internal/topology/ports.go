package topology

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// Port is one port that an item listens on.
type Port struct {
	Port     int32  `json:"port"`
	Protocol string `json:"protocol"`
	Name     string `json:"name,omitempty"`
	// Exposed lists what leads to the port, such as "Service web:80".
	Exposed []string `json:"exposed,omitempty"`
}

// addPorts gives each workload and external Service its ports: the ones that the containers declare, and the ones that the
// Services lead to, which a container may not declare.
func (b *builder) addPorts() {
	for _, w := range b.workloads {
		for _, c := range w.template.Spec.Containers {
			for _, p := range c.Ports {
				host := p.HostPort
				if w.template.Spec.HostNetwork {
					host = p.ContainerPort
				}
				exposed := ""
				if host != 0 {
					exposed = fmt.Sprintf("host port %d", host)
				}
				w.item.listen(p.ContainerPort, p.Protocol, p.Name, exposed)
			}
		}
	}
	for i := range b.cluster.Services.Items {
		s := &b.cluster.Services.Items[i]
		for _, target := range b.targets(s.Namespace, s.Name) {
			for _, p := range s.Spec.Ports {
				if number := b.targetPort(target, p); number != 0 {
					b.items[target].listen(number, p.Protocol, p.Name, exposure(s, p))
				}
			}
		}
	}
}

// exposure describes how a Service serves one of its ports.
func exposure(s *corev1.Service, p corev1.ServicePort) string {
	kind := "Service"
	if s.Spec.Type == corev1.ServiceTypeLoadBalancer {
		kind = "LoadBalancer"
	}
	out := fmt.Sprintf("%s %s:%d", kind, s.Name, p.Port)
	if p.NodePort != 0 {
		out += fmt.Sprintf(", node port %d", p.NodePort)
	}
	return out
}

// listen records a port of an item once, and what leads to it. Its first name wins; one that repeats the number says nothing.
func (it *Item) listen(number int32, protocol corev1.Protocol, name, exposed string) {
	protocol = cmp.Or(protocol, corev1.ProtocolTCP)
	if name == strconv.Itoa(int(number)) {
		name = ""
	}
	i := slices.IndexFunc(it.Ports, func(p Port) bool { return p.Port == number && p.Protocol == string(protocol) })
	if i < 0 {
		it.Ports = append(it.Ports, Port{Port: number, Protocol: string(protocol)})
		slices.SortFunc(it.Ports, func(a, b Port) int {
			return cmp.Or(cmp.Compare(a.Port, b.Port), cmp.Compare(a.Protocol, b.Protocol))
		})
		it.listen(number, protocol, name, exposed)
		return
	}
	p := &it.Ports[i]
	p.Name = cmp.Or(p.Name, name)
	if exposed != "" && !slices.Contains(p.Exposed, exposed) {
		p.Exposed = append(p.Exposed, exposed)
	}
}

// targetPort returns the port that a target listens on behind a port of a Service, or 0 when nothing tells it.
func (b *builder) targetPort(target string, p corev1.ServicePort) int32 {
	switch {
	case p.TargetPort.Type == intstr.String && p.TargetPort.StrVal != "":
		for _, w := range b.workloads {
			if w.item.ID != target {
				continue
			}
			for _, c := range w.template.Spec.Containers {
				for _, declared := range c.Ports {
					if declared.Name == p.TargetPort.StrVal {
						return declared.ContainerPort
					}
				}
			}
		}
		return 0
	case p.TargetPort.IntVal != 0:
		return p.TargetPort.IntVal
	}
	return p.Port
}

// connect links an item to what answers behind a Service, with the port that it listens on. The port of the Service is a
// number, a name, or nothing when the address does not give it. It returns the targets.
func (b *builder) connect(from, namespace, service, port, relation string, soft bool) []string {
	targets := b.targets(namespace, service)
	for _, target := range targets {
		b.link(from, target, relation, soft)
		b.carry(from, target, relation, b.behind(target, b.services[namespace+"/"+service], port))
	}
	return targets
}

// behind returns the port of a target that a port of a Service leads to. An address without a port can only mean the single one.
func (b *builder) behind(target string, s *corev1.Service, port string) string {
	for _, p := range s.Spec.Ports {
		if port != "" && port != p.Name && port != strconv.Itoa(int(p.Port)) || port == "" && len(s.Spec.Ports) > 1 {
			continue
		}
		if number := b.targetPort(target, p); number != 0 {
			return portText(number, string(p.Protocol))
		}
	}
	// These two only give an address: the port is the one of the target.
	if s.Spec.ClusterIP == corev1.ClusterIPNone || s.Spec.Type == corev1.ServiceTypeExternalName {
		return port
	}
	return ""
}

// port finds a port of an item by its number or its name. Without either, only a single port is certain.
func (it *Item) port(wanted string) string {
	for _, p := range it.Ports {
		if wanted == strconv.Itoa(int(p.Port)) || wanted != "" && wanted == p.Name || wanted == "" && len(it.Ports) == 1 {
			return portText(p.Port, p.Protocol)
		}
	}
	if _, err := strconv.ParseUint(wanted, 10, 16); err != nil {
		return ""
	}
	return wanted
}

// portText writes the protocol of a port only when it is not the usual one.
func portText(number int32, protocol string) string {
	if protocol == "" || protocol == string(corev1.ProtocolTCP) {
		return strconv.Itoa(int(number))
	}
	return fmt.Sprintf("%d/%s", number, protocol)
}

// schemePorts gives the port that an address uses when it names none.
var schemePorts = map[string]string{
	"http": "80", "https": "443", "mqtt": "1883", "mqtts": "8883", "redis": "6379", "postgres": "5432", "postgresql": "5432", "mysql": "3306", "amqp": "5672",
}

func schemePort(address string) string {
	scheme, _, _ := strings.Cut(address, "://")
	return schemePorts[scheme]
}
