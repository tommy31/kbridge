package topology

import (
	"cmp"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// nameStacks groups the workloads that are deployed together. Outside Argo CD, whose application names are unique, a name
// used in several namespaces is one stack in each.
func (b *builder) nameStacks() {
	namespaces := map[string]map[string]bool{}
	for _, w := range b.workloads {
		name, unique := stackOf(w.meta)
		if w.item.Stack = name; unique {
			continue
		}
		if namespaces[name] == nil {
			namespaces[name] = map[string]bool{}
		}
		namespaces[name][w.item.Namespace] = true
	}
	for _, w := range b.workloads {
		if _, unique := stackOf(w.meta); !unique && len(namespaces[w.item.Stack]) > 1 {
			w.item.Stack = w.item.Namespace + "/" + w.item.Stack
		}
	}
}

// stackOf reads the Argo CD application of a workload, else its usual labels, else takes its own name.
func stackOf(meta metav1.ObjectMeta) (name string, unique bool) {
	if app, _, ok := strings.Cut(meta.Annotations["argocd.argoproj.io/tracking-id"], ":"); ok {
		return app, true
	}
	if app := meta.Labels["argocd.argoproj.io/instance"]; app != "" {
		return app, true
	}
	return cmp.Or(meta.Labels["app.kubernetes.io/part-of"], meta.Labels["app.kubernetes.io/instance"],
		meta.Annotations["meta.helm.sh/release-name"], meta.Name), false
}
