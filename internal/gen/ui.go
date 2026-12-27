package gen

import (
	"errors"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
)

const uiRoleName = "kbridge-ui"

// UIManifests returns the cluster role of "kbridge ui" and its binding: it reads the managed resources, and no Secret.
func UIManifests(set *descriptor.Set, opts Options) ([]runtime.Object, error) {
	if opts.Namespace == "" || opts.ServiceAccount == "" {
		return nil, errors.New("namespace and service account are required")
	}
	var rules []rbacv1.PolicyRule
	groups, plurals := kindsByGroup(set)
	for _, group := range groups {
		rules = append(rules, rbacv1.PolicyRule{APIGroups: []string{group}, Resources: plurals[group], Verbs: []string{"get", "list"}})
	}
	rules = append(rules,
		rbacv1.PolicyRule{APIGroups: []string{api.Group}, Resources: []string{api.ProviderConfigPlural}, Verbs: []string{"list"}},
		// The interface finds the kinds of kbridge by the label of their CRDs, and a list cannot be limited to names.
		rbacv1.PolicyRule{APIGroups: []string{"apiextensions.k8s.io"}, Resources: []string{"customresourcedefinitions"}, Verbs: []string{"list"}},
	)
	meta := metav1.ObjectMeta{Name: uiRoleName, Labels: labels("")}
	version := rbacv1.SchemeGroupVersion.String()
	return []runtime.Object{
		&rbacv1.ClusterRole{TypeMeta: metav1.TypeMeta{APIVersion: version, Kind: "ClusterRole"}, ObjectMeta: meta, Rules: rules},
		&rbacv1.ClusterRoleBinding{
			TypeMeta: metav1.TypeMeta{APIVersion: version, Kind: "ClusterRoleBinding"}, ObjectMeta: meta,
			RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: uiRoleName},
			Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: opts.ServiceAccount, Namespace: opts.Namespace}},
		},
	}, nil
}
