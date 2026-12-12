#!/bin/sh
# Turns freshly started Talos guests into a running Kubernetes cluster and keeps its access in Secrets.
# Every step checks the current state first, so that a rerun of the Job finishes the work instead of breaking it.
set -eu

# The deadline bounds each wait, so that a guest that never answers fails the Job instead of hanging it.
WAIT_SECONDS="${WAIT_SECONDS:-900}"
WORK=/work
SECRETS_NAME="${CLUSTER_NAME}-talos-secrets"
TALOSCONFIG_NAME="${CLUSTER_NAME}-talosconfig"
KUBECONFIG_NAME="${CLUSTER_NAME}-kubeconfig"

# Writes one line per step, with its severity, for kubectl logs.
log() {
  printf '%s %s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$1" "$2"
}

# Stops the Job with a reason that says what to check.
fail() {
  log ERROR "$1"
  exit 1
}

# Refuses to start without the inputs that the ResourceGraphDefinition passes.
check_inputs() {
  for name in CLUSTER_NAME CONTROL_PLANES NAMESPACE INSTALLER_IMAGE SERVICE_SUBNET OWNER_NAME OWNER_UID; do
    eval "value=\${$name:-}"
    [ -n "$value" ] || fail "missing environment variable $name"
  done
  [ -d "$WORK" ] && [ -w "$WORK" ] || fail "$WORK is not a writable directory"
  command -v talosctl >/dev/null || fail "talosctl is not installed"
  command -v kubectl >/dev/null || fail "kubectl is not installed"
}

# Retries a command until it succeeds or the deadline passes.
wait_for() {
  description="$1"
  shift
  deadline=$(( $(date +%s) + WAIT_SECONDS ))
  until "$@" >/dev/null 2>&1; do
    [ "$(date +%s)" -lt "$deadline" ] || fail "timed out after ${WAIT_SECONDS}s waiting for $description"
    sleep 5
  done
  log INFO "$description"
}

# Ties a Secret to the cluster resource, so that deleting the cluster deletes its credentials.
own_secret() {
  kubectl -n "$NAMESPACE" patch secret "$1" --type merge -p "{\"metadata\":{\"ownerReferences\":[{\"apiVersion\":\"kro.run/v1alpha1\",\"kind\":\"TalosCluster\",\"name\":\"$OWNER_NAME\",\"uid\":\"$OWNER_UID\"}]}}" >/dev/null
}

# Stores a file in a Secret, created or replaced.
store_secret() {
  kubectl -n "$NAMESPACE" create secret generic "$1" --from-file="$2=$3" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  own_secret "$1"
}

# Keeps one PKI per cluster, because a new one would lock the client out of nodes that already run.
load_or_create_pki() {
  if kubectl -n "$NAMESPACE" get secret "$SECRETS_NAME" >/dev/null 2>&1; then
    kubectl -n "$NAMESPACE" get secret "$SECRETS_NAME" -o jsonpath='{.data.secrets\.yaml}' | base64 -d > "$WORK/secrets.yaml"
    log INFO "reused the PKI of Secret $SECRETS_NAME"
  else
    talosctl gen secrets -o "$WORK/secrets.yaml" >/dev/null
    store_secret "$SECRETS_NAME" secrets.yaml "$WORK/secrets.yaml"
    log INFO "created the PKI in Secret $SECRETS_NAME"
  fi
}

# The control-plane taint keeps workloads away, which leaves a cluster without workers unable to run them.
UNTAINT_CONTROL_PLANE='apiVersion: v1alpha1
kind: KubeNodeConfig
taints:
  node-role.kubernetes.io/control-plane:
    $patch: delete'

# Builds the machine configurations from the PKI, so that a rerun gives the same files.
generate_configs() {
  first_cp=$(echo "$CONTROL_PLANES" | awk '{print $1}')
  set -- --with-secrets "$WORK/secrets.yaml" --install-image "$INSTALLER_IMAGE" --install-disk /dev/sda \
    --output-types controlplane,worker,talosconfig --output "$WORK/gen" --force
  # Talos leaves out of its API certificate any node address inside a Kubernetes subnet.
  set -- "$@" --config-patch "$(printf 'apiVersion: v1alpha1\nkind: KubeNetworkConfig\nserviceSubnets:\n  - %s\n' "$SERVICE_SUBNET")"
  # A cluster without workers runs its workloads on the control plane.
  [ -n "${WORKERS:-}" ] || set -- "$@" --config-patch-control-plane "$UNTAINT_CONTROL_PLANE"
  [ -z "${KUBERNETES_VERSION:-}" ] || set -- "$@" --kubernetes-version "$KUBERNETES_VERSION"
  talosctl gen config "$CLUSTER_NAME" "https://${first_cp}:6443" "$@" >/dev/null
  export TALOSCONFIG="$WORK/gen/talosconfig"
  # shellcheck disable=SC2086
  talosctl config endpoint $CONTROL_PLANES >/dev/null
  talosctl config node "$first_cp" >/dev/null
  log INFO "generated the machine configurations for endpoint https://${first_cp}:6443"
}

# Tells a configured node, which trusts the PKI, from one still in maintenance mode.
node_is_configured() {
  talosctl -n "$1" -e "$1" version >/dev/null 2>&1
}

# A node in maintenance mode answers without a client certificate.
node_in_maintenance() {
  talosctl -n "$1" -e "$1" get disks --insecure >/dev/null 2>&1
}

# A node answers either way once its API is up.
node_answers() {
  node_is_configured "$1" || node_in_maintenance "$1"
}

# Sends the configuration with the transport that the node accepts at this point of its life.
apply_config() {
  node="$1"
  file="$2"
  wait_for "Talos API answers on $node" node_answers "$node"
  if node_is_configured "$node"; then
    talosctl -n "$node" -e "$node" apply-config --file "$file" --mode auto >/dev/null
    log INFO "reapplied the configuration of $node"
  else
    talosctl -n "$node" -e "$node" apply-config --insecure --file "$file" >/dev/null
    log INFO "applied the configuration of $node"
  fi
}

# Starts etcd once, since a second bootstrap is refused by a cluster that already has its data.
bootstrap_etcd() {
  first_cp=$(echo "$CONTROL_PLANES" | awk '{print $1}')
  wait_for "$first_cp trusts the cluster PKI" node_is_configured "$first_cp"
  deadline=$(( $(date +%s) + WAIT_SECONDS ))
  until output=$(talosctl -n "$first_cp" -e "$first_cp" bootstrap 2>&1); do
    case "$output" in
      *AlreadyExists*) log INFO "etcd already bootstrapped on $first_cp"; return ;;
      # A node that has just taken its configuration refuses the bootstrap until its services are ready.
      *"not available yet"*)
        [ "$(date +%s)" -lt "$deadline" ] || fail "timed out after ${WAIT_SECONDS}s waiting to bootstrap $first_cp"
        sleep 5 ;;
      *) fail "bootstrap of $first_cp failed: $output" ;;
    esac
  done
  log INFO "bootstrapped etcd on $first_cp"
}

# The API server answers readyz once etcd and the control plane run.
api_ready() {
  kubectl --kubeconfig "$WORK/kubeconfig" get --raw /readyz
}

# Every node has registered and reports Ready, which needs the network plugin to run.
nodes_ready() {
  expected=$(echo "$CONTROL_PLANES ${WORKERS:-}" | wc -w)
  ready=$(kubectl --kubeconfig "$WORK/kubeconfig" get nodes --no-headers 2>/dev/null | awk '$2 == "Ready"' | wc -l)
  [ "$ready" -eq "$expected" ]
}

# Fetches the admin kubeconfig and waits for every node, so that the Job only succeeds on a working cluster.
publish_access() {
  first_cp=$(echo "$CONTROL_PLANES" | awk '{print $1}')
  talosctl -n "$first_cp" -e "$first_cp" kubeconfig "$WORK/kubeconfig" --force >/dev/null
  store_secret "$TALOSCONFIG_NAME" talosconfig "$WORK/gen/talosconfig"
  store_secret "$KUBECONFIG_NAME" kubeconfig "$WORK/kubeconfig"
  log INFO "stored Secrets $TALOSCONFIG_NAME and $KUBECONFIG_NAME"
  wait_for "the API server of $CLUSTER_NAME is ready" api_ready
  wait_for "all nodes of $CLUSTER_NAME are Ready" nodes_ready
}

check_inputs
load_or_create_pki
generate_configs
for node in $CONTROL_PLANES; do
  apply_config "$node" "$WORK/gen/controlplane.yaml"
done
for node in ${WORKERS:-}; do
  apply_config "$node" "$WORK/gen/worker.yaml"
done
bootstrap_etcd
publish_access
log INFO "cluster $CLUSTER_NAME is running"
