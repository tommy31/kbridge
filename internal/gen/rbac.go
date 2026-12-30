package gen

import (
	"maps"
	"slices"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
)

const roleName = "kbridge"

// namespaceRules keep credentials, leader election and events within the namespace of the controller.
var namespaceRules = []rbacv1.PolicyRule{
	{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"get"}},
	{APIGroups: []string{"coordination.k8s.io"}, Resources: []string{"leases"}, Verbs: []string{"get", "create", "update"}},
	{APIGroups: []string{""}, Resources: []string{"events"}, Verbs: []string{"create", "patch"}},
}

// discoveryRules let the controller read its own pod and run the discovery Jobs and Deployments next to it.
var discoveryRules = []rbacv1.PolicyRule{
	{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}},
	{APIGroups: []string{"batch"}, Resources: []string{"jobs"}, Verbs: []string{"get", "create", "delete"}},
	{APIGroups: []string{"apps"}, Resources: []string{"deployments"}, Verbs: []string{"get", "create", "update", "delete"}},
}

// discoverable reports whether a resource describes a discovery.
func discoverable(r *descriptor.Resource) bool { return r.Spec.Discovery != nil }

// roleRules adds the discovery workloads only when an enabled resource can be discovered.
func roleRules(set *descriptor.Set) []rbacv1.PolicyRule {
	rules := slices.Clone(namespaceRules)
	if slices.ContainsFunc(set.Resources, discoverable) {
		rules = append(rules, discoveryRules...)
	}
	return rules
}

// rbac returns the cluster-wide and namespaced permissions of the controller and their bindings.
func rbac(set *descriptor.Set, opts Options) []runtime.Object {
	subjects := []rbacv1.Subject{{Kind: "ServiceAccount", Name: opts.ServiceAccount, Namespace: opts.Namespace}}
	meta := metav1.ObjectMeta{Name: roleName, Labels: labels("")}
	namespaced := metav1.ObjectMeta{Name: roleName, Namespace: opts.Namespace, Labels: labels("")}
	ref := func(kind string) rbacv1.RoleRef {
		return rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: kind, Name: roleName}
	}
	typeMeta := func(kind string) metav1.TypeMeta {
		return metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: kind}
	}
	return []runtime.Object{
		&rbacv1.ClusterRole{TypeMeta: typeMeta("ClusterRole"), ObjectMeta: meta, Rules: clusterRules(set)},
		&rbacv1.ClusterRoleBinding{TypeMeta: typeMeta("ClusterRoleBinding"), ObjectMeta: meta, RoleRef: ref("ClusterRole"), Subjects: subjects},
		&rbacv1.Role{TypeMeta: typeMeta("Role"), ObjectMeta: namespaced, Rules: roleRules(set)},
		&rbacv1.RoleBinding{TypeMeta: typeMeta("RoleBinding"), ObjectMeta: namespaced, RoleRef: ref("Role"), Subjects: subjects},
	}
}

// clusterRules limits the CRD read to exactly the ones the controller checks at startup.
func clusterRules(set *descriptor.Set) []rbacv1.PolicyRule {
	crdNames := []string{api.ProviderConfigCRD}
	creatable := map[string][]string{}
	for _, r := range set.Resources {
		c := r.Spec.CRD
		if discoverable(r) {
			creatable[c.Group] = append(creatable[c.Group], api.Plural(c.Kind))
		}
		crdNames = append(crdNames, api.CRDName(c.Kind, c.Group))
	}
	var rules []rbacv1.PolicyRule
	groups, byGroup := kindsByGroup(set)
	for _, group := range groups {
		plurals := byGroup[group]
		rules = append(rules,
			rbacv1.PolicyRule{APIGroups: []string{group}, Resources: plurals, Verbs: []string{"get", "list", "watch", "update", "patch"}},
			rbacv1.PolicyRule{APIGroups: []string{group}, Resources: suffixed(plurals, "/status"), Verbs: []string{"get", "update", "patch"}},
			rbacv1.PolicyRule{APIGroups: []string{group}, Resources: suffixed(plurals, "/finalizers"), Verbs: []string{"update"}},
		)
		// Discovery creates the managed resources of the kinds that describe one, and only those.
		if names := creatable[group]; len(names) > 0 {
			rules = append(rules, rbacv1.PolicyRule{APIGroups: []string{group}, Resources: slices.Sorted(slices.Values(names)), Verbs: []string{"create"}})
		}
	}
	if slices.ContainsFunc(set.Resources, func(r *descriptor.Resource) bool { return len(r.Spec.SecretRefs) > 0 }) {
		// Values referenced by secretRefs live in the namespace of each resource, hence a cluster-wide get, without list or watch.
		rules = append(rules, rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"get"}})
	}
	if slices.ContainsFunc(set.Resources, discoverable) {
		// Discovery records how its last pass ended in the status of the ProviderConfig.
		rules = append(rules, rbacv1.PolicyRule{APIGroups: []string{api.Group}, Resources: []string{api.ProviderConfigPlural + "/status"}, Verbs: []string{"get", "patch"}})
	}
	return append(rules,
		rbacv1.PolicyRule{APIGroups: []string{api.Group}, Resources: []string{api.ProviderConfigPlural}, Verbs: []string{"get", "list", "watch"}},
		rbacv1.PolicyRule{APIGroups: []string{"events.k8s.io"}, Resources: []string{"events"}, Verbs: []string{"create", "patch"}},
		rbacv1.PolicyRule{APIGroups: []string{"apiextensions.k8s.io"}, Resources: []string{"customresourcedefinitions"}, Verbs: []string{"get"}, ResourceNames: crdNames},
	)
}

// kindsByGroup returns the sorted API groups of the enabled resources, and the sorted plurals of each group.
func kindsByGroup(set *descriptor.Set) ([]string, map[string][]string) {
	plurals := map[string][]string{}
	for _, r := range set.Resources {
		plurals[r.Spec.CRD.Group] = append(plurals[r.Spec.CRD.Group], api.Plural(r.Spec.CRD.Kind))
	}
	for _, names := range plurals {
		slices.Sort(names)
	}
	return slices.Sorted(maps.Keys(plurals)), plurals
}

// suffixed appends suffix to every name.
func suffixed(names []string, suffix string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = n + suffix
	}
	return out
}
