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

// namespaceRules are the permissions the controller needs in its own namespace only:
// credentials and leader election.
var namespaceRules = []rbacv1.PolicyRule{
	{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"get"}},
	{APIGroups: []string{"coordination.k8s.io"}, Resources: []string{"leases"}, Verbs: []string{"get", "create", "update"}},
	{APIGroups: []string{""}, Resources: []string{"events"}, Verbs: []string{"create", "patch"}},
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
		&rbacv1.Role{TypeMeta: typeMeta("Role"), ObjectMeta: namespaced, Rules: namespaceRules},
		&rbacv1.RoleBinding{TypeMeta: typeMeta("RoleBinding"), ObjectMeta: namespaced, RoleRef: ref("Role"), Subjects: subjects},
	}
}

// clusterRules grants access to the managed resources, the ProviderConfigs, events, and a
// read of exactly the CRDs the controller checks at startup.
func clusterRules(set *descriptor.Set) []rbacv1.PolicyRule {
	crdNames := []string{api.ProviderConfigPlural + "." + api.Group}
	byGroup := map[string][]string{}
	for _, r := range set.Resources {
		c := r.Spec.CRD
		plural := api.Plural(c.Kind)
		byGroup[c.Group] = append(byGroup[c.Group], plural)
		crdNames = append(crdNames, plural+"."+c.Group)
	}
	var rules []rbacv1.PolicyRule
	for _, group := range slices.Sorted(maps.Keys(byGroup)) {
		plurals := slices.Sorted(slices.Values(byGroup[group]))
		rules = append(rules,
			rbacv1.PolicyRule{APIGroups: []string{group}, Resources: plurals, Verbs: []string{"get", "list", "watch", "update", "patch"}},
			rbacv1.PolicyRule{APIGroups: []string{group}, Resources: suffixed(plurals, "/status"), Verbs: []string{"get", "update", "patch"}},
			rbacv1.PolicyRule{APIGroups: []string{group}, Resources: suffixed(plurals, "/finalizers"), Verbs: []string{"update"}},
		)
	}
	if slices.ContainsFunc(set.Resources, func(r *descriptor.Resource) bool { return len(r.Spec.SecretRefs) > 0 }) {
		// Values referenced by secretRefs live in the namespace of each resource. get only: the
		// controller reads one Secret by name, without a cache, and checks its export annotation.
		rules = append(rules, rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"get"}})
	}
	return append(rules,
		rbacv1.PolicyRule{APIGroups: []string{api.Group}, Resources: []string{api.ProviderConfigPlural}, Verbs: []string{"get", "list", "watch"}},
		rbacv1.PolicyRule{APIGroups: []string{"events.k8s.io"}, Resources: []string{"events"}, Verbs: []string{"create", "patch"}},
		rbacv1.PolicyRule{APIGroups: []string{"apiextensions.k8s.io"}, Resources: []string{"customresourcedefinitions"}, Verbs: []string{"get"}, ResourceNames: crdNames},
	)
}

// suffixed appends suffix to every name.
func suffixed(names []string, suffix string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = n + suffix
	}
	return out
}
