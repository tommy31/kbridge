# Operating kbridge

This guide covers what a cluster operator and an application team need once kbridge runs : connecting a provider account, writing managed resources, reading their status, and handling drift, adoption and deletion. Installation is in the [README](../README.md).

## ProviderConfig

A `ProviderConfig` (cluster-scoped, `kbridge.io/v1alpha1`) connects one provider account. Managed resources name it in `spec.providerConfigRef`.

![A Record of the namespace web reaches the ProviderConfig, which allows that namespace and names a Secret of the kbridge namespace; a Record of another namespace is refused.](images/credentials.png)

| Field | Required | Description |
|---|---|---|
| `spec.provider` | yes | Name of the `Provider` descriptor, for example `aws` or `cloudflare`. A resource of another provider cannot use it. |
| `spec.allowedNamespaces` | yes | Namespaces whose resources may use it. `"*"` allows every namespace. |
| `spec.credentials.source` | yes | `Secret`, `WebIdentity` or `PodIdentity`. Only `awsSigV4` providers accept the last two. |
| `spec.credentials.secretRef.name` | with `Secret` | Secret in the controller namespace. |
| `spec.credentials.assumeRoleARN` | no | AWS role assumed with the base credentials, for cross-account access. |
| `spec.credentials.stsRegion` | with `WebIdentity` or `assumeRoleARN` | Region of the STS endpoint. kbridge never guesses it. |
| `spec.endpoint` | for a self-hosted provider | Base URL of the API : HTTPS, or HTTP with `insecureAllowHTTP`, without query or final slash. |
| `spec.insecureSkipTLSVerify` | no | `true` accepts any certificate from the API. Only for a self-hosted provider. See [Self-hosted APIs](#self-hosted-apis). |
| `spec.insecureAllowHTTP` | no | `true` accepts an `http://` endpoint. Only for a self-hosted provider. See [Self-hosted APIs](#self-hosted-apis). |
| `spec.discovery` | no | Creates a managed resource for each external object that exists and has none. See [Discovering existing objects](discovery.md). |
| `spec.values` | no | String values exposed to descriptor expressions as `config`, for example the Cloudflare `accountId`. |

- `spec.endpoint` looks like `https://192.168.1.1/proxy/network/integration/v1`. Only a provider whose descriptor sets `selfHosted` takes it.

Secret keys by provider authentication type :

| Auth type | Keys |
|---|---|
| `bearer` | `token` |
| `header` | `value` |
| `basic` | `username`, `password` |
| `awsSigV4` | `accessKeyId`, `secretAccessKey`, optional `sessionToken` |

`WebIdentity` uses the token that IRSA mounts (`AWS_ROLE_ARN`, `AWS_WEB_IDENTITY_TOKEN_FILE`). `PodIdentity` uses the EKS Pod Identity agent (`AWS_CONTAINER_CREDENTIALS_FULL_URI`, `AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE`). kbridge does not fall back to the default AWS credential chain.

kbridge reads Secrets directly from the API server and reuses them for 5 minutes. A rotated Secret applies within 5 minutes, or at once when the `ProviderConfig` changes.

Examples : [`providerconfig-aws.yaml`](examples/providerconfig-aws.yaml), [`providerconfig-aws-irsa.yaml`](examples/providerconfig-aws-irsa.yaml), [`providerconfig-cloudflare.yaml`](examples/providerconfig-cloudflare.yaml), [`providerconfig-proxmox.yaml`](examples/providerconfig-proxmox.yaml), [`providerconfig-unifi.yaml`](examples/providerconfig-unifi.yaml).

### AWS setup

Create the Secret, then the `ProviderConfig` that names it. `allowedNamespaces` lists the namespaces whose buckets may use the credentials. The pods of an EKS cluster can use [`providerconfig-aws-irsa.yaml`](examples/providerconfig-aws-irsa.yaml) instead, which needs no Secret.

```bash
# The access key pair goes in the controller namespace, under the Secret that the ProviderConfig names.
read -rs AWS_ACCESS_KEY_ID
read -rs AWS_SECRET_ACCESS_KEY
kubectl -n kbridge create secret generic aws-credentials \
  --from-file=accessKeyId=<(printf '%s' "$AWS_ACCESS_KEY_ID") \
  --from-file=secretAccessKey=<(printf '%s' "$AWS_SECRET_ACCESS_KEY")
unset AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY
```

Apply this file with `kubectl apply -f` once its values are yours :

```yaml
# The AWS credentials come from the Secret kbridge/aws-credentials (keys accessKeyId and secretAccessKey).
apiVersion: kbridge.io/v1alpha1
kind: ProviderConfig
metadata:
  name: aws-prod
spec:
  provider: aws
  allowedNamespaces: [web]
  credentials:
    source: Secret
    secretRef:
      name: aws-credentials
```


### Self-hosted APIs

The Proxmox VE, UniFi, Home Assistant, TrueNAS, Sonarr, Radarr and HolyArrs providers talk to your own installation, so their address is not known in advance. Their descriptors set `selfHosted`, and `spec.endpoint` of the `ProviderConfig` gives the base URL : `https://<node>:8006/api2/json` for Proxmox VE, with any node of the cluster. Requests then go only to the host of that endpoint.

kbridge trusts the system certificate authorities only, so it refuses the self-signed certificate that Proxmox VE and a new UniFi gateway install by default. Either :

- install a trusted certificate, for example with the ACME support built into Proxmox VE, or
- mount the authority in a directory of the controller pod, `/etc/pve/pve-root-ca.pem` of any node for Proxmox VE, and set `SSL_CERT_DIR` to that directory. The system authorities stay trusted.

A `ProviderConfig` of such a provider can also set `insecureSkipTLSVerify: true`, which accepts a self-signed certificate. The connection stays encrypted, but nothing proves who answers : whoever can intercept it reads the credentials. Keep it for a trusted network, and prefer a trusted certificate or `SSL_CERT_DIR`.

An application that serves HTTP only, such as one reached by its Service name inside the cluster, needs `insecureAllowHTTP: true` next to its `http://` endpoint. Without it, kbridge refuses the `ProviderConfig` and sends nothing. Nothing is encrypted then : whoever sees the traffic between kbridge and the application reads the credentials.

```yaml
apiVersion: kbridge.io/v1alpha1
kind: ProviderConfig
metadata:
  name: holyarrs
spec:
  provider: holyarrs
  allowedNamespaces: [web]
  endpoint: http://holyarrs.web.svc.cluster.local:6262/api/v1
  insecureAllowHTTP: true
  credentials:
    source: Secret
    secretRef:
      name: holyarrs-api-key
```

Create a dedicated Proxmox VE user and its token on a node. The role covers storage management only, and [Proxmox VE virtual machines](proxmox-vm.md#creating-the-api-token) lists what guests need; `Datastore.Audit` lets kbridge see every storage. Without it, every storage looks absent and every create fails :

```bash
pveum user add kbridge@pve --comment "kbridge controller"
pveum role add KbridgeStorage --privs "Datastore.Allocate,Datastore.Audit"
pveum acl modify /storage --users kbridge@pve --roles KbridgeStorage
pveum user token add kbridge@pve kbridge --privsep 0
```

Store the whole header in the Secret, with the token secret that the last command prints :

```bash
# The Secret holds the whole Authorization header, which kbridge sends as it is.
read -rs PVE_SECRET
printf 'PVEAPIToken=kbridge@pve!kbridge=%s' "$PVE_SECRET" | kubectl -n kbridge create secret generic proxmox-token --from-file=value=/dev/stdin
unset PVE_SECRET
```

## Managed resources

Every generated CRD has the same top-level shape. Only `forProvider` depends on the descriptor.

| Field | Required | Default | Description |
|---|---|---|---|
| `spec.providerConfigRef` | yes | | Name of the `ProviderConfig`. |
| `spec.forProvider` | yes | | Desired state of the external object, validated by the descriptor schema. Fields listed as immutable cannot change after creation; the API server rejects the update. |
| `spec.driftPolicy` | no | descriptor's policy, `Reapply` for the shipped ones | `Reapply`, `Alert` or `Ignore`. See [Drift](#drift). |
| `spec.deletionPolicy` | no | `Delete` | `Delete` removes the external object with the resource; `Orphan` keeps it. |

Examples : [`s3-bucket.yaml`](examples/s3-bucket.yaml), [`r2-bucket.yaml`](examples/r2-bucket.yaml) and the other R2 examples of [Cloudflare R2 buckets](cloudflare-r2.md#examples), [`proxmox-storage.yaml`](examples/proxmox-storage.yaml), [`proxmox-vm.yaml`](examples/proxmox-vm.yaml).

```bash
kubectl -n web get buckets.s3.aws.kbridge.io
kubectl -n web describe buckets.s3.aws.kbridge.io media
```

### Status

| Field | Description |
|---|---|
| `status.conditions` | `Ready` and `Synced`, see below. |
| `status.atProvider` | External object state as the descriptor's `observe` expression projects it. |
| `status.observedGeneration` | Last spec generation applied to the external object. |
| `status.lastSyncTime` | End of the last sync. |
| `status.secretVersions` | For a kind with write-only values, the version of each referenced Secret last sent. Never the value. |
| `status.createRejected` | `true` after the provider refused the last create, which means the resource created nothing. Absent otherwise. |

`Ready` is `True` (reason `Available`) once the external object exists and has been read. It turns `False` with `ExternallyDeleted` when the object disappears and is not recreated in the same sync : either the policy does not recreate it, or the provider refused the new create. `status.atProvider` is then cleared.

`Synced` tells whether the last sync succeeded and the external object matches the spec :

| Status | Reason | Meaning and action |
|---|---|---|
| True | `Synced` | The external object matches the spec. |
| True | `DriftIgnored` | Fields differ and the policy is `Ignore`. |
| False | `Drifted` | Fields differ and the policy is `Alert`. Fix the external object, or switch to `Reapply`. |
| False | `ImmutableDrift` | An immutable field differs. kbridge never changes immutable fields : recreate the object, or align the spec through a new resource. |
| True or False | `ExternallyDeleted` | The external object was deleted outside kbridge and the policy is `Ignore` (True) or `Alert` (False). |
| False | `AlreadyExists` | An object matching the spec exists, but kbridge did not create it. See [Adoption](#adoption). |
| False | `AdoptionError` | The `kbridge.io/adopt` annotation cannot be followed without a guess. See [Adopting by fields](#adopting-by-fields). |
| False | `CreatePending` | A previous create may have succeeded, and the object cannot be found without its identifier. See [Interrupted creates](#interrupted-creates). |
| False | `CreateRejected` | The provider refused the create, so nothing was created. The message holds the status and the provider's error. kbridge creates the object again at the next sync, or after the retry delay when the status is retryable. |
| False | `ProviderConfigError` | The `ProviderConfig` is missing, belongs to another provider, or does not allow the namespace. The resource syncs as soon as the `ProviderConfig` is created or its spec corrected. |
| False | `CredentialsError` | The Secret is missing or lacks a key, or the credential source does not fit the provider. |
| False | `SecretError` | A Secret referenced by the spec, such as `valueSecretRef`, is missing, lacks the key, or lacks the annotation `kbridge.io/allow-export: "true"`. |
| False | `UpdateIneffective` | The update calls succeeded but the fields still differ : the descriptor's update or observe expression is wrong. |
| False | `APIError` | The provider API refused a request. The message holds the status and the provider's error. |
| False | `ReconcileError` | Any other failure, such as a network error. |

- `ExternallyDeleted` : remove the `kbridge.io/external-name` annotation, or switch to `Reapply`, to create the object again.
- `AdoptionError` : the annotation names no field or one the spec does not set, several objects match, or the object is already managed.

## Sync cycle

A resource syncs when it is created, when its spec or annotations change, when its `ProviderConfig` is created or the spec of that `ProviderConfig` changes, and then every drift interval of its descriptor, 10 minutes by default, plus up to 10 % jitter. Each sync reads the resource from the API server rather than from the informer cache, so a stale copy is never mistaken for a spec change.

![One sync : kbridge reads the external object, creates it when it does not exist, updates it when it differs, then writes the status.](images/sync-cycle.png)

Retries :

- Statuses listed as `retryable` in the provider descriptor and network errors retry with exponential backoff, from 1 second to 15 minutes. A `Retry-After` header sets the delay. A create refused with a retryable client error before it wrote anything retries the same way, see [Interrupted creates](#interrupted-creates).
- Other API errors and configuration errors wait for the next drift interval, or for a change to the resource or to the spec of its `ProviderConfig`.

The rate limit of the provider descriptor is a budget per `ProviderConfig` and per process. Requests of one `ProviderConfig` share it, so separate accounts get separate budgets. Processes do not share a budget :

- the controller has one budget per `ProviderConfig` for all the resources of its kinds;
- each discovery workload of a `ProviderConfig`, a `Job` or a `Deployment` (see [Discovering existing objects](discovery.md)), has a budget of its own, so during a discovery pass the requests toward a `ProviderConfig` can reach twice the descriptor limit;
- the controller reconciles on one replica only, the leader elected among its replicas, so a second replica adds no budget.

The controller sets no client-side limit on its requests to the Kubernetes API. API Priority and Fairness paces them on the server.

## Events

kbridge records an event on the resource for each action on its external object. Events name fields, never their values.

| Reason | Type | When |
|---|---|---|
| `Created` | Normal | The external object was created. |
| `Updated` | Normal | Fields were sent to the external object : a spec change, a drift reverted or a new value of a referenced Secret. The message lists the fields. |
| `Adopted` | Normal | kbridge recorded the identifier of an object that an interrupted create had left, or that the `kbridge.io/adopt` annotation identifies. |
| `Deleted` | Normal | The external object was deleted with the resource. |
| `Orphaned` | Normal | The resource was deleted and its `Orphan` policy left the external object in place. |
| `DriftDetected`, `ImmutableDrift`, `ExternallyDeleted` | Warning | See [Drift](#drift). |

A failed sync records no event : its reason and message are in the `Synced` condition.

## Drift

A spec change is intended, so kbridge applies it without reporting drift. A difference found without a spec change is drift.

kbridge compares only the top-level fields present both in `spec.forProvider` and in the observed state. A field left out of `forProvider` is not managed. Values must match exactly; numbers compare by value. A map compares as a whole, so a tag added on the provider side is drift.

| Policy | Mutable field drift | External deletion |
|---|---|---|
| `Reapply` | Reported, then reverted. | Reported, then recreated. |
| `Alert` | Reported. `Synced=False`, reason `Drifted`. | Reported. `Ready=False`, not recreated. |
| `Ignore` | Not reported. `Synced=True`, reason `DriftIgnored`. | Not reported. `Ready=False`, not recreated. |

![After a change made by hand, Reapply reports the drift and reverts it, Alert reports it and leaves the object as it is, Ignore does not report it.](images/drift-policies.png)

Immutable field drift is never reverted. It sets `Synced=False` with reason `ImmutableDrift` under every policy, and is reported unless the policy is `Ignore`.

A drift report consists of :

- a Warning event on the resource, with reason `DriftDetected`, `ImmutableDrift` or `ExternallyDeleted`;
- a JSON log line `drift detected` with group, kind, namespace, name, reason, fields and policy;
- an increment of `kbridge_drift_detected_total`.

Events and logs name the fields that differ, never their values.

## Adoption

kbridge never takes over an object it did not create, unless the resource asks for it. When the read finds an object matching a new resource, the resource gets `Synced=False` with reason `AlreadyExists`, and kbridge leaves the object alone.

To adopt the object, set its identifier as the external name. For S3 and R2 buckets, the identifier is the bucket name :

```bash
kubectl -n web annotate buckets.s3.aws.kbridge.io media kbridge.io/external-name=acme-web-media
```

[Discovery](discovery.md) writes such resources for you, from the objects that exist.

kbridge then converges the object to the spec. With `deletionPolicy: Delete`, it also deletes the object when the resource is deleted.

### Adopting by fields

When the provider assigns the identifier, as for a DNS record, the identifier is not known when the manifest is written, and a manifest generated by a tool such as kro cannot carry it. The `kbridge.io/adopt` annotation names instead the `spec.forProvider` fields that identify the object :

```yaml
apiVersion: dns.unifi.kbridge.io/v1alpha1
kind: Record
metadata:
  name: nas
  namespace: web
  annotations:
    kbridge.io/adopt: name,type
spec:
  providerConfigRef: unifi-home
  forProvider:
    name: nas.home.arpa
    type: A
    content: 192.168.1.10
    ttl: 300
```

While the resource has no external name, kbridge lists the objects of the provider before it creates one :

- One object has the same value for every named field : kbridge records its identifier, emits `Adopted`, and converges the object to the spec. Here the record keeps its identifier and gets the content and the TTL of the spec.
- No object has them : kbridge creates the object, as without the annotation.
- Several objects have them, or the only one is already managed by another resource of the same `ProviderConfig` : kbridge changes nothing and reports `AdoptionError`. Name more fields, or set `kbridge.io/external-name`.

The annotation is a permission to take over an object that something else made, and with `deletionPolicy: Delete` to delete it with the resource. Name fields that tell the object apart from every other one.

It needs a descriptor with a `discovery` section, which every shipped descriptor has except `cloudflare/secrets-store-secret`; without one, the resource reports `AdoptionError`. Each sync of a resource that has no external name yet lists the objects of its kind and reads each object that it has not read in the last five minutes, so the annotation costs API calls until the object is adopted or created, and none afterwards. An unmanaged object whose identifying fields change in the provider can take up to five minutes to be recognised.

## Interrupted creates

kbridge sets the `kbridge.io/external-create-pending` annotation (a timestamp) before it creates an object. It removes the annotation once it has recorded the identifier in `kbridge.io/external-name`. When a sync finds the annotation, kbridge knows that this resource started a create :

- If the descriptor can read the object from spec fields, as for S3 and R2, kbridge finds the object and records its identifier.
- If the resource carries the [`kbridge.io/adopt`](#adopting-by-fields) annotation, kbridge looks the object up by these fields: it takes over the one it finds, and creates the object again when there is none.
- Otherwise, if the read needs the identifier and the spec alone gives it, as for settings that exist once under a fixed name, kbridge reads the object under that name : it takes it over when it is there, and creates it again otherwise.
- Otherwise, if the read needs the identifier assigned by the provider, kbridge cannot tell whether the create succeeded. It stops with reason `CreatePending` rather than risk a duplicate. Check the provider. Then either set `kbridge.io/external-name` to the created object and remove the pending annotation, or remove only the pending annotation to create the object again.

A create that the provider refuses is not an interrupted one. When the provider answers a request of the create with a client error that it does not ask to retry, such as `400` or `409`, and no earlier request of that create wrote anything, nothing was created. Requests that only read, such as the lookup of an identifier by its name, do not count, and neither does a request that kbridge could not build : the reason is `CreateRejected`, and kbridge sends the create again at the next sync, or as soon as the spec changes. The pending annotation stays on the resource until a create succeeds; no manual step is needed.

A client error that the provider asks to retry, such as `429` when the descriptor lists it in `retryable`, is a refusal too when no earlier request of that create wrote anything. The reason is still `CreateRejected`, but kbridge retries the create after the `Retry-After` delay of the provider, or with the backoff when the response has none. The same applies to a resource deleted in that state, which is released without any request.

kbridge records the refusal in `status.createRejected`, and a later sync error does not erase it. If someone then creates an object under the same name, the resource did not create it : it reports `AlreadyExists`, and kbridge neither adopts nor deletes that object until the resource names it in `kbridge.io/external-name`.

A server error, even a retryable one such as `503`, a network error, or a refusal of a later request of the create does not tell whether an object exists, and leaves the resource in `CreatePending` when only the provider knows its identifier.

Deleting a resource follows the same rule :

- After a refused create, the resource holds no object : kbridge releases it without any request.
- In `CreatePending`, for a descriptor whose read needs the identifier, kbridge keeps the resource and reports `CreatePending`. Set `kbridge.io/external-name` to the identifier to delete the object, or remove the pending annotation to release the resource without deleting anything.

## Deletion

kbridge adds the `kbridge.io/finalizer` finalizer to every resource. When the resource is deleted :

- with `deletionPolicy: Delete`, kbridge runs the delete operation, treats "not found" as done, then removes the finalizer;
- with `deletionPolicy: Orphan`, or when nothing was ever created, it removes the finalizer and leaves the external object.

kbridge never deletes data inside an object. Deleting a non-empty S3 bucket fails with `BucketNotEmpty`; the resource stays with `Synced=False` and reason `APIError` until the bucket is emptied. To release the resource and keep the external object, set `spec.deletionPolicy: Orphan`.

Delete the resources before their `ProviderConfig`. Without it kbridge has no credentials to delete the external object : the resource stays with `Synced=False` and reason `ProviderConfigError`, and its deletion goes on as soon as the `ProviderConfig` exists again.

## Metrics

The metrics endpoint (`--metrics-addr`, port 8080, service `kbridge-metrics`) exposes the controller-runtime metrics and :

| Metric | Type | Labels | Description |
|---|---|---|---|
| `kbridge_drift_detected_total` | counter | `group`, `kind`, `policy` | Drift reports. |
| `kbridge_resources_drifted` | gauge | `group`, `kind` | Resources whose external object currently differs from the spec and is left so : `Alert` drift, immutable drift, external deletion under `Alert`. |
| `kbridge_api_requests_total` | counter | `provider`, `method`, `code` | Provider API requests; `code` is the HTTP status, or `error` when no response arrived. |
| `kbridge_api_request_duration_seconds` | histogram | `provider` | Provider API latency. |
| `kbridge_api_rate_limit_wait_seconds` | histogram | `provider` | Time a provider API request waited for its rate limit token, from 1 ms to about 2 minutes. Long waits mean the requests of a ProviderConfig queue behind its rate limit. |

Alert on `kbridge_resources_drifted > 0` and on `increase(kbridge_drift_detected_total[1h]) > 0`.

## Security model

- Credentials live only in Secrets of the controller namespace.
- When an enabled kind has write-only values (`secretRefs`, such as the Cloudflare Secrets Store secret), the controller can `get` Secrets in every namespace. It reads only the Secret a resource names, in the namespace of that resource, without a cache, and sends a value only if the Secret carries `kbridge.io/allow-export: "true"`. The annotation lets the owner of a Secret decide : someone allowed to create a resource but not to read the Secret cannot export it. Without such a kind, the controller can `get` Secrets of its own namespace only.
- With a kind that describes a discovery, the controller can create resources of that kind in every namespace, write the status of the `ProviderConfig`s, and manage Jobs and Deployments in its own namespace. Discovery creates resources only in the namespace that the `ProviderConfig` names, which `allowedNamespaces` must hold.
- `allowedNamespaces` decides which application namespaces may spend a `ProviderConfig`'s credentials.
- Requests go over HTTPS, only to hosts that the provider's `allowedHosts` patterns match, or to the host of the `ProviderConfig` endpoint for a self-hosted provider. kbridge verifies certificates unless such a `ProviderConfig` sets `insecureSkipTLSVerify`, and it sends a request over HTTP only when such a `ProviderConfig` sets `insecureAllowHTTP`. Redirects are never followed, and responses are capped at 4 MiB.
- Logs, events and conditions never contain secret values or field values.
- The container runs as a non-root user with a read-only root filesystem and no capabilities.
