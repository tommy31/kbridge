# Installing kbridge with Helm

The chart installs the controller, the CRDs of the shipped providers and the RBAC they need. It is the same content as `kubectl apply -k deploy`, with values for what an installation changes.

The chart creates no `ProviderConfig`, no Secret and no managed resource: kbridge manages nothing until a `ProviderConfig` and its Secret exist. See [Operating kbridge](operating.md).

## Usage

The CI publishes the chart to `oci://ghcr.io/tommy31/charts/kbridge` for each `v*` tag. A chart version runs the image of the same version.

```bash
helm install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.8.0 --namespace kbridge --create-namespace
```

To upgrade, including the CRDs:

```bash
helm upgrade kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.9.0 --namespace kbridge
```

Install one release per cluster: the CRDs, the `ClusterRole` and its binding are cluster-wide and named `kbridge`.

From a checkout, the chart in `charts/kbridge` has the version `0.0.0`, for which no image exists: set `image.tag`.

```bash
helm install kbridge charts/kbridge --namespace kbridge --create-namespace --set image.tag=0.8.0
```

## Parameters

| Value | Default | Description |
|---|---|---|
| `image.repository` | `ghcr.io/tommy31/kbridge` | Image of the controller. |
| `image.tag` | chart version | Image tag. |
| `image.pullPolicy` | `IfNotPresent` | Pull policy. |
| `imagePullSecrets` | `[]` | Secrets to pull the image from a private registry. |
| `replicaCount` | `2` | Replicas. Leader election lets only one reconcile. |
| `logLevel` | `info` | `debug`, `info`, `warn` or `error`. |
| `resources` | 50m and 64Mi requested, 500m and 256Mi at most | Resources of the controller. |
| `serviceAccount.create` | `true` | Create the service account. When `false`, the account named below must exist. |
| `serviceAccount.name` | `kbridge` | Service account of the controller. The RBAC is bound to it. |
| `serviceAccount.annotations` | `{}` | Annotations of the service account, such as an IAM role. |
| `providers` | `[]` | Providers and resources to install. Empty installs every resource. |
| `crds.install` | `true` | Install and upgrade the CRDs with the release. |
| `crds.keep` | `true` | Keep the CRDs when the release is uninstalled. |
| `serviceMonitor.enabled` | `false` | Create a `ServiceMonitor`. Needs the CRDs of the Prometheus operator. |
| `serviceMonitor.interval` | `60s` | Scrape interval. |
| `serviceMonitor.labels` | `{}` | Labels that the Prometheus selects `ServiceMonitor` objects with. |
| `nodeSelector`, `tolerations`, `affinity` | empty | Scheduling of the controller. |

## CRDs

The CRDs are templates of the chart, not files of its `crds/` directory, so that `helm upgrade` upgrades them: the controller checks at startup that the CRD of every resource serves the version it expects.

Every CRD carries `helm.sh/resource-policy: keep`, so `helm uninstall` leaves them in the cluster. Deleting a CRD deletes its resources, and kbridge then deletes the external objects whose `deletionPolicy` is `Delete`. To remove kbridge completely, delete the managed resources first, then the CRDs:

```bash
kubectl get crd -l app.kubernetes.io/part-of=kbridge
```

With `crds.keep=false`, uninstalling the release deletes the CRDs and their resources. With `crds.install=false`, install the CRDs yourself before the controller:

```bash
kbridge gen --descriptors providers | kubectl apply -f -
```

## Choosing the providers

By default the release installs the CRDs of every resource and runs every controller. `providers` narrows it. An entry names a provider, or one resource as `provider/resource`; `kbridge validate --descriptors providers` lists them.

```yaml
# values.yaml
providers:
  - radarr
  - sonarr/quality-profile
  - sonarr/custom-format
```

The release then installs the CRDs of these resources only, grants the controller rights on them only, and starts it with the matching `--resources`. The `ProviderConfig` CRD is always installed. An entry that matches nothing fails the render.

Removing an entry on upgrade stops the controller of its resources. With `crds.keep=true` their CRDs and objects stay in the cluster, unmanaged; with `crds.keep=false` Helm deletes the CRDs and their objects, and the external objects are left as they are because no controller runs for them.

With `crds.install=false`, pass the same selection to `kbridge gen --resources`, which takes `provider/resource` entries only.

## Examples

A single replica with a `ServiceMonitor` that a kube-prometheus-stack release named `monitoring` selects:

```yaml
# values.yaml
replicaCount: 1
serviceMonitor:
  enabled: true
  labels:
    release: monitoring
```

```bash
helm install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.8.0 --namespace kbridge --create-namespace -f values.yaml
```

## Development

`charts/kbridge/files/generated.yaml` is the output of `kbridge gen`. `make manifests` writes it together with `deploy/generated.yaml`, and a test fails when either is stale. The chart reads the file as data: it moves the RBAC to the namespace and the service account of the release, and adds the keep policy to the CRDs.

`make test-chart` lints the chart and renders it with the values that change its manifests. It needs `helm`.
