#!/bin/sh
# Tests what the chart renders: the generated CRDs and RBAC, and the values that change them.
#
# Usage: sh charts/kbridge/tests/render_test.sh
set -eu

command -v helm > /dev/null || {
	echo "helm is not installed" >&2
	exit 1
}

chart="$(dirname "$0")/.."
failed=0

# render <helm template arguments> prints the manifests of a release named kbridge in the namespace prod.
render() {
	helm template kbridge "$chart" --namespace prod "$@"
}

# check <name> <expected count> <pattern> <helm template arguments> counts the rendered lines that match the pattern.
check() {
	name="$1" want="$2" pattern="$3"
	shift 3
	got="$(render "$@" | grep -c -e "$pattern" || true)"
	if [ "$got" = "$want" ]; then
		echo "ok   $name"
		return
	fi
	echo "FAIL $name: $got lines match '$pattern', expected $want"
	failed=1
}

crds="$(grep -c '^kind: CustomResourceDefinition$' "$chart/files/generated.yaml")"
[ "$crds" -gt 0 ] || {
	echo "files/generated.yaml holds no CRD: run make manifests" >&2
	exit 1
}

check "every generated CRD is rendered" "$crds" '^kind: CustomResourceDefinition$'
check "every CRD is kept on uninstall" "$crds" 'helm.sh/resource-policy: keep'
check "crds.keep=false drops the keep policy" 0 'helm.sh/resource-policy' --set crds.keep=false
check "crds.install=false renders no CRD" 0 '^kind: CustomResourceDefinition$' --set crds.install=false
check "crds.install=false keeps the RBAC" 1 '^kind: ClusterRole$' --set crds.install=false
# The Role, the RoleBinding, both binding subjects, the ServiceAccount, the Deployment and the Service.
check "namespaced objects and subjects follow the release namespace" 7 '^ *namespace: prod$'
check "nothing stays in the namespace of the generated file" 0 'namespace: kbridge$'
# Both binding subjects and the Deployment.
check "the RBAC and the pod follow serviceAccount.name" 3 'ame: robot$' --set serviceAccount.name=robot --set serviceAccount.create=false
check "serviceAccount.create=false renders no account" 0 '^kind: ServiceAccount$' --set serviceAccount.create=false
check "the image tag defaults to the chart version" 1 'image: "ghcr.io/tommy31/kbridge:0.0.0"$'
check "image.tag overrides the chart version" 1 'image: "ghcr.io/tommy31/kbridge:1.2.3"$' --set image.tag=1.2.3
check "no ServiceMonitor by default" 0 '^kind: ServiceMonitor$'
check "serviceMonitor.enabled renders one" 1 '^kind: ServiceMonitor$' --set serviceMonitor.enabled=true
# An integer that a template writes as 1e+06 is refused by the API server.
check "integers keep their notation" 0 ': [0-9.]*e+[0-9]*$'

exit "$failed"
