# Installing kbridge with Helm

The chart installs the controller, the CRDs of the providers you choose and the RBAC they need. This page goes from an empty cluster to a first managed resource.

The chart creates no `ProviderConfig`, no Secret and no managed resource : kbridge manages nothing until you create them, which steps 4 to 6 do.

## Guided installation

The example manages a Cloudflare DNS record. Every provider follows the same steps, and [its page](#setup-of-each-provider) has the blocks to paste.

### Before you start

- A Kubernetes cluster and `kubectl` pointed at it.
- Helm 3.8 or later, which reads charts from an OCI registry.
- The credentials of the API to manage : here a Cloudflare API token with the permission *Zone > DNS > Edit*.

### 1. Choose the providers

`providers` lists what the release installs. An entry is a provider, or one of its resources as `provider/resource`. Without it, the chart installs every provider.

| Provider | Entry | Setup |
|---|---|---|
| AWS S3 | `aws` | [Operating kbridge](operating.md#aws-setup) |
| Cloudflare | `cloudflare` | [DNS](cloudflare-dns.md#setup), [R2](cloudflare-r2.md#setup), [Secrets Store](cloudflare-secrets-store.md#setup) |
| Proxmox VE | `proxmox` | [Virtual machines](proxmox-vm.md#setup) |
| UniFi | `unifi` | [DNS](unifi-dns.md#setup), [networks and firewall](unifi-network.md#setup) |
| Home Assistant | `home-assistant` | [Home Assistant](home-assistant.md#setup) |
| TrueNAS | `truenas` | [TrueNAS](truenas.md#setup) |
| Sonarr | `sonarr` | [Sonarr](sonarr.md#setup) |
| Radarr | `radarr` | [Radarr](radarr.md#setup) |
| HolyArrs | `holyarrs` | [HolyArrs](holyarrs.md#setup) |

### 2. Install the chart

```bash
helm upgrade --install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.10.1 \
  --namespace kbridge --create-namespace --set 'providers={cloudflare/dns-record}'
```

The same choice in a values file, to keep in Git :

```yaml
# values.yaml
providers:
  - cloudflare/dns-record
```

```bash
helm upgrade --install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.10.1 \
  --namespace kbridge --create-namespace -f values.yaml
```

### 3. Check the controller

```bash
kubectl -n kbridge rollout status deployment/kbridge
kubectl get crd -l app.kubernetes.io/part-of=kbridge
```

```text
deployment "kbridge" successfully rolled out
NAME                                CREATED AT
providerconfigs.kbridge.io          2026-01-12T09:14:03Z
records.dns.cloudflare.kbridge.io   2026-01-12T09:14:03Z
```

Two pods run, and leader election lets one of them reconcile.

### 4. Store the credentials

The token goes in a Secret of the controller namespace. The command reads it from the keyboard, so the shell history never holds it.

```bash
# The token goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs CF_TOKEN
printf '%s' "$CF_TOKEN" | kubectl -n kbridge create secret generic cloudflare-token --from-file=token=/dev/stdin
unset CF_TOKEN
```

### 5. Create the ProviderConfig

The `ProviderConfig` names the Secret and lists the namespaces whose resources may use it. Save this file, set `accountId`, then apply it with `kubectl apply -f` :

```yaml
# The API token comes from the Secret kbridge/cloudflare-token (key token); descriptors read the account from values.accountId.
apiVersion: kbridge.io/v1alpha1
kind: ProviderConfig
metadata:
  name: cloudflare-prod
spec:
  provider: cloudflare
  allowedNamespaces: [web]
  credentials:
    source: Secret
    secretRef:
      name: cloudflare-token
  values:
    accountId: REPLACE_WITH_ACCOUNT_ID
```

### 6. Create a first resource

```bash
kubectl create namespace web
```

Save this manifest as `cloudflare-dns-record.yaml`, with your zone ID and your names :

```yaml
# Cloudflare assigns the identifier of this proxied CNAME, which kbridge stores in the kbridge.io/external-name annotation.
apiVersion: dns.cloudflare.kbridge.io/v1alpha1
kind: Record
metadata:
  name: www
  namespace: web
spec:
  providerConfigRef: cloudflare-prod
  forProvider:
    zoneId: 0123456789abcdef0123456789abcdef
    name: www.example.com
    type: CNAME
    content: acme-web.pages.dev
    proxied: true
    comment: managed by kbridge
```

```bash
kubectl apply -f cloudflare-dns-record.yaml
```

### 7. Check the result

```bash
kubectl -n web get records.dns.cloudflare.kbridge.io
```

```text
NAME   READY   SYNCED   EXTERNAL-NAME                      AGE
www    True    True     372e67954025e0ba6aaa6d586b9e0b59   30s
```

The record now exists in Cloudflare. Change it in the dashboard and kbridge puts the spec back at the next sync; delete the resource and the record goes with it.

### When a step fails

The reason is in the `Synced` condition of the resource :

```bash
kubectl -n web describe records.dns.cloudflare.kbridge.io www
```

- `no matches for kind`, when you apply a manifest : the provider is not in `providers`. Add it and run the `helm upgrade` of step 2 again.
- `ProviderConfigError` : the `ProviderConfig` does not exist, belongs to another provider, or does not list the namespace of the resource in `allowedNamespaces`.
- `CredentialsError` : the Secret is missing from the `kbridge` namespace, or lacks the key that the provider reads.
- `APIError` : the API refused the request. The message holds its answer, most often a token without the right permission.
- `AlreadyExists` : the object exists and kbridge did not create it. [Adoption](operating.md#adoption) takes it over.

[Status](operating.md#status) lists every reason.

### Setup of each provider

Each page has the same steps with its own Secret, `ProviderConfig` and first resource : [Cloudflare DNS](cloudflare-dns.md#setup), [Cloudflare R2](cloudflare-r2.md#setup), [Cloudflare Secrets Store](cloudflare-secrets-store.md#setup), [Proxmox VE](proxmox-vm.md#setup), [UniFi DNS](unifi-dns.md#setup), [UniFi networks and firewall](unifi-network.md#setup), [Home Assistant](home-assistant.md#setup), [TrueNAS](truenas.md#setup), [Sonarr](sonarr.md#setup), [Radarr](radarr.md#setup), [HolyArrs](holyarrs.md#setup) and [AWS S3](operating.md#aws-setup).

## Upgrading

A chart version runs the image of the same version, and an upgrade also upgrades the CRDs :

```bash
helm upgrade kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.10.1 --namespace kbridge -f values.yaml
```

Install one release per cluster : the CRDs, the `ClusterRole` and its binding are cluster-wide and named `kbridge`.

## Uninstalling

Delete the managed resources first, so that kbridge deletes the external objects whose `deletionPolicy` is `Delete`, or leaves them when it is `Orphan` :

```bash
kubectl -n web delete records.dns.cloudflare.kbridge.io --all
helm uninstall kbridge --namespace kbridge
```

The CRDs stay in the cluster, as [CRDs](#crds) explains.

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

The CRDs are templates of the chart, so `helm upgrade` upgrades them. At startup, the controller checks that the CRD of every resource serves the version it expects.

Every CRD carries `helm.sh/resource-policy: keep`, so `helm uninstall` leaves them in the cluster. Deleting a CRD deletes its resources, and kbridge then deletes the external objects whose `deletionPolicy` is `Delete`. To remove kbridge completely, delete the managed resources first, then the CRDs :

```bash
kubectl get crd -l app.kubernetes.io/part-of=kbridge
```

With `crds.keep=false`, uninstalling the release deletes the CRDs and their resources. With `crds.install=false`, install the CRDs yourself before the controller :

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

A single replica with a `ServiceMonitor` that a kube-prometheus-stack release named `monitoring` selects :

```yaml
# values.yaml
replicaCount: 1
serviceMonitor:
  enabled: true
  labels:
    release: monitoring
```

```bash
helm install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.10.1 --namespace kbridge --create-namespace -f values.yaml
```
