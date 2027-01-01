# Composing with kro

kbridge manages one external object per custom resource and leaves composition to dedicated tools. [kro](https://kro.run) (Kube Resource Orchestrator) groups resources of any kind into a new API, creates them in dependency order, and passes values from one to the next. Since kbridge resources are ordinary custom resources with standard conditions, kro composes them like any other kind.

This page uses kro 0.10 (`kro.run/v1alpha1`). Crossplane v2 compositions can also compose kbridge resources; the outputs and readiness rules below apply to them as well.

![One HomeNetwork resource becomes a Zone, a Network and a Policy in order, which kbridge turns into a zone, a VLAN and a firewall policy of the UniFi gateway.](images/kro-composition.png)

## What a kbridge resource exposes

| Field | Content | Use in kro |
|---|---|---|
| `metadata.annotations["kbridge.io/external-name"]` | Identifier of the external object, set once it is created. | Pass a bucket name or a server-assigned identifier to another resource. |
| `status.atProvider` | External state as the descriptor's `observe` expression projects it, for example `region` for an S3 bucket or `path` for a Proxmox VE storage. | Outputs of the instance, or values for dependent resources. |
| `status.conditions` | `Ready` and `Synced`, each with `observedGeneration`. See [Status](operating.md#status). | `readyWhen`. |
| `spec.forProvider` | Desired state. | Values known before creation. |

`status.atProvider` holds only what the descriptor observes. A value the API returns but `observe` leaves out is not available : add it to the descriptor if a dependent resource needs it.

## Readiness

kro cannot tell on its own when a kbridge resource has reached its external object. Without `readyWhen`, a dependent resource could read an empty `status.atProvider` or a missing external name. Choose the condition the dependents need :

| Dependents need | `readyWhen` |
|---|---|
| The external object to exist | `${bucket.status.conditions.exists(c, c.type == "Ready" && c.status == "True")}` |
| The external object to match the current spec | the line above, plus `${bucket.status.conditions.exists(c, c.type == "Synced" && c.status == "True" && c.observedGeneration == bucket.metadata.generation)}` |

The `observedGeneration` check makes a condition count only once kbridge has processed the latest spec. `readyWhen` can reference only the resource itself, by its id.

Under the `Alert` drift policy, drift sets `Synced` to `False` and keeps it there until someone fixes the external object or the spec. A `readyWhen` on `Synced` then blocks every dependent resource for as long as the drift lasts : use `Ready` alone when dependents only need the object to exist.

## One example per resource

Each shipped resource has a short graph that passes instance values into the kbridge resource, then reads its external name and `status.atProvider` back into a ConfigMap and the instance status :

| Resource | Example | Values in | Values out |
|---|---|---|---|
| S3 bucket | [`s3-bucket-rgd.yaml`](examples/kro/s3-bucket-rgd.yaml) | `app`, `region` | bucket name, region |
| R2 bucket | [`r2-bucket-rgd.yaml`](examples/kro/r2-bucket-rgd.yaml) | `site`, `jurisdiction` | bucket name, jurisdiction |
| DNS record | [`ingress-dns-rgd.yaml`](examples/kro/ingress-dns-rgd.yaml) | an existing Ingress : host, load balancer, `dns.kbridge.io/proxied` annotation | record name, record ID |
| Secrets Store secret | [`worker-secret-rgd.yaml`](examples/kro/worker-secret-rgd.yaml) | `secret`, `key`, `storeId`, `name`; the instance names a Kubernetes Secret, never the value | secret ID, store ID and secret name |
| Proxmox VE storage | [`proxmox-storage-rgd.yaml`](examples/kro/proxmox-storage-rgd.yaml) | `storage`, `path` | storage name, path |
| Proxmox VE virtual machine | [`cluster-node-rgd.yaml`](examples/kro/cluster-node-rgd.yaml) | `vmid`, `node`, `address` | MAC address, power state |
| UniFi DNS records | [`local-names-rgd.yaml`](examples/kro/local-names-rgd.yaml) | `proxy`, `address`, `names` | none |
| UniFi port forward and DNS record | [`published-service-rgd.yaml`](examples/kro/published-service-rgd.yaml) | `host`, `address`, `port`, `targetPort` | none |
| UniFi DNS record | [`ingress-local-dns-rgd.yaml`](examples/kro/ingress-local-dns-rgd.yaml) | an existing Ingress : host, load balancer | record name, record ID |
| Home Assistant script and automation | [`evening-routine-rgd.yaml`](examples/kro/evening-routine-rgd.yaml) | `routine`, `light`, `at` | script ID |
| TrueNAS dataset, NFS share and snapshot task | [`nas-share-rgd.yaml`](examples/kro/nas-share-rgd.yaml) | `dataset`, `network` | dataset name, exported path |
| Sonarr tag and series | [`series-request-rgd.yaml`](examples/kro/series-request-rgd.yaml) | `tvdbId`, `tag` | title, path |
| Radarr tag and movie | [`movie-request-rgd.yaml`](examples/kro/movie-request-rgd.yaml) | `tmdbId`, `tag` | title, path |
| GitHub directories, Radarr custom formats and quality profiles | [`radarr-trash-profiles-rgd.yaml`](examples/kro/radarr-trash-profiles-rgd.yaml) | `templateUrls`, `qualityProfiles`: see [TRaSH Guides profiles](trash-guides.md) | none |
| GitHub directories, Sonarr custom formats and quality profiles | [`sonarr-trash-profiles-rgd.yaml`](examples/kro/sonarr-trash-profiles-rgd.yaml) | the same | none |
| UniFi network, zone, policy and list | [`lab-network-rgd.yaml`](examples/kro/lab-network-rgd.yaml) | `name`, `vlanId`, `gateway`, `dhcpStart`, `dhcpStop` | zone ID, network ID |

## Example : a WebStorage API

[`web-storage-rgd.yaml`](examples/kro/web-storage-rgd.yaml) defines a `WebStorage` kind with three resources :

1. `media`, an S3 bucket, and `static`, an R2 bucket. Neither references the other, so kro creates them in parallel.
2. `config`, a ConfigMap holding the names and regions of both buckets. It references `media` and `static`, so kro creates it once both are ready.

The instance status exposes the same outputs :

```yaml
status:
  mediaBucket: ${media.metadata.annotations["kbridge.io/external-name"]}
  mediaRegion: ${media.status.atProvider.region}
```

### Install

kro validates templates against the CRDs installed in the cluster, so install kbridge and its CRDs, and create the `ProviderConfig`s the templates name, before the `ResourceGraphDefinition`. The example uses `aws-prod` and `cloudflare-prod` from [`providerconfig-aws.yaml`](examples/providerconfig-aws.yaml) and [`providerconfig-cloudflare.yaml`](examples/providerconfig-cloudflare.yaml), which allow the `web` namespace.

```bash
helm install kro oci://registry.k8s.io/kro/charts/kro \
  --namespace kro-system --create-namespace --version=0.10.0 \
  --set rbac.mode=aggregation
kubectl apply -f docs/examples/kro/rbac.yaml
kubectl apply -f docs/examples/kro/web-storage-rgd.yaml
kubectl apply -f docs/examples/kro/web-storage.yaml
```

With `rbac.mode=aggregation`, kro can manage only the kinds that an aggregated `ClusterRole` grants, including the instance kinds its own `ResourceGraphDefinition`s create : without a rule for `webstorages`, the graph is accepted but its controller fails with `cache sync timeout`. [`rbac.yaml`](examples/kro/rbac.yaml) grants the instance kinds of the examples, the kbridge kinds, their `status` subresource and ConfigMaps. The default mode, `unrestricted`, gives kro every permission in the cluster and makes anyone who can create a `ResourceGraphDefinition` a cluster administrator.

### Follow the instance

```bash
kubectl -n web get webstorages
kubectl -n web get buckets.s3.aws.kbridge.io,buckets.r2.cloudflare.kbridge.io
kubectl -n web get configmap acme-storage -o yaml
```

The instance reports kro's `state` and conditions. When it stays in progress, the kbridge resources say why in their `Synced` reason, for example `AlreadyExists` or `CredentialsError`.

## Who owns what

| Change | Handled by |
|---|---|
| Someone edits the bucket in the AWS console | kbridge, under the drift policy of the resource. |
| Someone edits the kbridge resource with `kubectl` | kro, which applies its template again. |
| Someone edits the `WebStorage` instance | kro updates the kbridge resources, then kbridge updates the buckets. |

Fields immutable in the descriptor stay immutable through kro. Changing `prefix` on an existing instance changes the bucket names, which the API server refuses for both buckets. The instance reports the error and nothing is recreated. Create a new instance instead.

## Deletion

kro deletes resources in reverse dependency order : the ConfigMap first, then both buckets. Each kbridge resource then follows its own `deletionPolicy`. In the example, the S3 bucket is deleted and the R2 bucket is kept, because its template sets `deletionPolicy: Orphan`.

The kbridge finalizer holds a resource until its external object is gone, and kro waits for that before it finishes. A non-empty S3 bucket therefore blocks the deletion of the instance with `BucketNotEmpty`, as described in [Deletion](operating.md#deletion). To delete the instance and keep such a bucket, set `deletionPolicy: Orphan` in the template.

## Reading an existing kbridge resource

A resource that another team manages can feed a graph without kro taking it over. `externalRef` reads it and never changes it :

```yaml
resources:
  - id: shared
    externalRef:
      apiVersion: storage.proxmox.kbridge.io/v1alpha1
      kind: Storage
      metadata:
        name: backups
        namespace: infra
```

Its fields are then available like those of any other resource, for example `${shared.status.atProvider.path}`.
