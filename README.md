# kbridge

kbridge is a single, generic Kubernetes controller that manages objects in external HTTP APIs from custom resources. A YAML descriptor describes each resource kind : the CRD schema, the HTTP calls that read, create, update and delete the external object, and the projection of the API response back into the spec shape. Adding a provider or a resource kind needs no Go code.

Documentation : [kbridge.no-sla.site](https://kbridge.no-sla.site).

kbridge detects drift : on every sync it compares the external object with the spec, then reapplies the spec, raises an alert, or ignores the difference, as the resource's drift policy says.

> **Status : early development**

## How it works

1. `kbridge gen` turns the descriptors into CRDs and RBAC.
2. `kbridge run` starts one controller per enabled resource kind.
3. For each custom resource, the controller resolves its `ProviderConfig` and credentials, reads the external object, creates it when absent, compares it with `spec.forProvider`, and calls the update operation for the fields that differ.
4. The result goes to `status`: conditions `Ready` and `Synced`, and the observed state in `status.atProvider`. Drift also produces Kubernetes events, log lines and Prometheus metrics.

## How kbridge differs from Crossplane

> **kbridge is for the HTTP API that nobody wrote a provider for : a home gateway, a NAS, an internal service.**

[Crossplane](https://www.crossplane.io) also manages external resources from Kubernetes, and kbridge borrows its conventions : `forProvider`, a `ProviderConfig`, the external-name annotation. Someone who knows Crossplane can read a kbridge manifest at once. The two tools differ in how a provider is made and in how much they cover.

| | Crossplane | kbridge |
|---|---|---|
| A provider is | A program with its own controllers, installed as a package. | A folder of YAML descriptors that one controller reads. |
| Adding a resource kind | Code to write or generate, then a provider release. | One descriptor and its test cases, without Go. |
| What runs | The Crossplane core, plus a pod for each provider. | One controller for every provider. |
| Composition | Built in, with compositions and functions. | Left to a tool such as [kro](docs/composing-with-kro.md), or to Crossplane itself. |
| Catalogue | The large clouds, with thousands of resource kinds. | A few dozen kinds, mostly for APIs that have no provider elsewhere. |

A resource is described with the [descriptor reference](docs/descriptor-reference.md), and `kbridge test` checks the descriptor without a cluster.

The two can run in the same cluster. A kbridge resource is an ordinary custom resource with standard conditions, so a Crossplane composition can create it next to the managed resources of a Crossplane provider.

## Quick start

Install the controller with Helm, with the providers you need. Here, AWS :

```bash
helm upgrade --install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.8.0 \
  --namespace kbridge --create-namespace --set 'providers={aws}'
```

[Installing kbridge with Helm](docs/helm.md) walks through every step with the output to expect, and each provider page has its own blocks to paste.

Store the AWS credentials in the controller namespace, without putting them on the command line :

```bash
# The access key pair goes in the controller namespace, under the Secret that the ProviderConfig names.
read -rs AWS_ACCESS_KEY_ID
read -rs AWS_SECRET_ACCESS_KEY
kubectl -n kbridge create secret generic aws-credentials \
  --from-file=accessKeyId=<(printf '%s' "$AWS_ACCESS_KEY_ID") \
  --from-file=secretAccessKey=<(printf '%s' "$AWS_SECRET_ACCESS_KEY")
unset AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY
```

Create a `ProviderConfig` and a bucket, from a checkout of this repository :

```bash
kubectl apply -f docs/examples/providerconfig-aws.yaml
kubectl apply -f docs/examples/s3-bucket.yaml
kubectl -n web get buckets.s3.aws.kbridge.io
```

`docs/examples/` also holds an IRSA `ProviderConfig` and the Cloudflare R2, Proxmox VE, UniFi, Home Assistant, TrueNAS, Sonarr and Radarr equivalents. The last six are self-hosted : see [Self-hosted APIs](docs/operating.md#self-hosted-apis) first. The test suite validates every example against the generated CRDs.

## Commands

Exit codes : `0` on success, `1` for invalid descriptors, flags or runtime errors, `2` for a missing or unknown command.

### `kbridge validate`

Loads and validates the descriptors, then lists the enabled resources.

| Flag | Required | Default | Description |
|---|---|---|---|
| `--descriptors` | yes | | Directory holding `Provider` and `Resource` descriptors. It is searched recursively. Hidden entries and `testdata` directories are skipped. |
| `--resources` | no | all | Comma-separated `provider/resource` list to enable. |

### `kbridge test`

Runs the `ResourceTest` cases of the enabled resources against scripted HTTP calls, without network or cluster. Prints one line per case and exits with `1` when a case fails. See [Writing a provider](docs/writing-a-provider.md#5-test).

| Flag | Required | Default | Description |
|---|---|---|---|
| `--descriptors` | yes | | As for `validate`. |
| `--resources` | no | all | As for `validate`. |
| `--run` | no | all | Regular expression selecting cases by `provider/resource: case name`. |

### `kbridge gen`

Prints the CRDs, `ClusterRole`, `Role` and bindings the enabled resources need, as YAML documents on stdout. `make manifests` writes the output for the shipped providers to `deploy/generated.yaml`; a test fails when that file is stale.

| Flag | Required | Default | Description |
|---|---|---|---|
| `--descriptors` | yes | | As for `validate`. |
| `--resources` | no | all | As for `validate`. |
| `--namespace` | no | `kbridge` | Namespace the controller runs in. The `Role` (Secrets, leases, events) is created there. |
| `--service-account` | no | `kbridge` | Service account the controller runs as. |

```bash
./bin/kbridge gen --descriptors providers --resources aws/s3-bucket > s3.yaml
```

### `kbridge run`

Runs the controllers until it receives SIGINT or SIGTERM. At startup it checks that the CRD of every enabled resource is installed and serves the expected version.

| Flag | Required | Default | Description |
|---|---|---|---|
| `--descriptors` | yes | | As for `validate`. The image ships the descriptors in `/providers`. |
| `--resources` | no | all | As for `validate`. |
| `--namespace` | yes | | Namespace of the credential Secrets and the leader election lease. The deployment passes the pod namespace. |
| `--kubeconfig` | no | in-cluster | Kubeconfig file. Without it, kbridge uses the pod service account and never reads `~/.kube/config`. |
| `--metrics-addr` | no | `:8080` | Prometheus metrics address; `0` disables it. |
| `--health-addr` | no | `:8081` | Address of `/healthz` and `/readyz`; `0` disables it. |
| `--leader-elect` | no | `true` | Elect a leader so that only one replica reconciles. |
| `--workers` | no | `4` | Concurrent reconciles per resource kind. |
| `--log-level` | no | `info` | `debug`, `info`, `warn` or `error`. Logs are JSON on stderr; `debug` adds one line per API request. |

### `kbridge discover`

Prints a managed resource for each external object of a `ProviderConfig` that has none, or creates them with `--apply`. It only reads the provider API. The controller runs this command itself when the `ProviderConfig` sets `spec.discovery`: see [Discovering existing objects](docs/discovery.md).

| Flag | Required | Default | Description |
|---|---|---|---|
| `--descriptors` | yes | | As for `validate`. |
| `--resources` | no | all | As for `validate`. |
| `--namespace` | yes | | Namespace of the credential Secrets. |
| `--provider-config` | yes | | `ProviderConfig` whose objects are discovered. |
| `--target-namespace` | no | `spec.discovery.namespace` | Namespace of the managed resources. |
| `--apply` | no | `false` | Create the resources. Without it, kbridge prints them as YAML on stdout. |
| `--watch` | no | `false` | Run a pass at every `spec.discovery.interval` until stopped. Needs `--apply`. |
| `--kubeconfig` | no | in-cluster | As for `run`. |
| `--log-level` | no | `info` | As for `run`. |

It exits with `1` when an object could not be taken over; the others are still printed or created.

### `kbridge list`

Lists the managed resources of a cluster, of every kind whose CRD kbridge generated. It runs on a workstation : it reads the kubeconfig as `kubectl` does, needs no descriptor, and only reads the cluster.

| Flag | Required | Default | Description |
|---|---|---|---|
| `--kubeconfig` | no | `KUBECONFIG`, then `~/.kube/config` | Kubeconfig file. |
| `--context` | no | current context | Kubeconfig context. |
| `--namespace` | no | every namespace | Namespace to list. |
| `--provider` | no | every provider | Provider to list, such as `unifi`. |

```bash
./bin/kbridge list --provider unifi
```

```text
PROVIDER   KIND     NAMESPACE   NAME     PROVIDERCONFIG   READY   SYNCED                  EXTERNAL-NAME   AGE
unifi      Record   web         nas      unifi-home       True    True                    id-1            3h
unifi      Record   arr         radarr   unifi-home       -       False (CreatePending)   -               10m
```

`READY` and `SYNCED` show the status of the condition, with its reason when it is not `True`. The account of the kubeconfig needs to list the CRDs and the managed resources.

### `kbridge list providers`

Lists the `ProviderConfig`s of a cluster : what each one reaches, and the namespaces that may use it. It reads the cluster as `kbridge list` does, and never reads a Secret.

| Flag | Required | Default | Description |
|---|---|---|---|
| `--kubeconfig` | no | `KUBECONFIG`, then `~/.kube/config` | Kubeconfig file. |
| `--context` | no | current context | Kubeconfig context. |
| `--provider` | no | every provider | Provider to list, such as `unifi`. |

```bash
./bin/kbridge list providers
```

```text
NAME         PROVIDER   ENDPOINT                NAMESPACES   DISCOVERY    DISCOVERED   AGE
aws-prod     aws        -                       *            -            -            2d
unifi-home   unifi      https://192.0.2.1/api   web,arr      Continuous   True         60m
```

`DISCOVERY` is the mode of `spec.discovery`, and `DISCOVERED` the status of the `Discovered` condition, with its reason when it is not `True`.

## Documentation

- [Installing kbridge with Helm](docs/helm.md): the chart, its values, and how it handles the CRDs.
- [Operating kbridge](docs/operating.md): `ProviderConfig`, credentials, managed resource fields, status, drift, adoption, deletion, metrics.
- [Discovering existing objects](docs/discovery.md): create the managed resources of objects that already exist, once or continuously.
- [Descriptor reference](docs/descriptor-reference.md): every field of `Provider` and `Resource` descriptors, and the expression variables.
- [Writing a provider](docs/writing-a-provider.md): how to describe a new API, with the pitfalls to avoid.
- [Cloudflare DNS records](docs/cloudflare-dns.md): zone, record fields, identifiers, and an Ingress followed with kro.
- [Cloudflare Secrets Store](docs/cloudflare-secrets-store.md): secrets for Workers, with the value read from a Kubernetes Secret, and a kro type that publishes one.
- [Cloudflare R2 buckets](docs/cloudflare-r2.md): token, `ProviderConfig`, bucket fields, examples, and the R2 API behaviour kbridge relies on.
- [UniFi DNS records](docs/unifi-dns.md): API key, site, record fields and identifiers on a UniFi gateway such as a UDM Pro.
- [UniFi networks and firewall](docs/unifi-network.md): VLANs, zones, policies and lists of a UniFi gateway, named instead of identified, and the choice of a drift policy.
- [Home Assistant](docs/home-assistant.md): automations, scripts and scenes, with the token, the fields and the limits of the editor API.
- [TrueNAS](docs/truenas.md): datasets, NFS and SMB shares and snapshot tasks, and what deleting a dataset does.
- [Sonarr](docs/sonarr.md): settings, indexers, download clients, profiles, custom formats and series, named instead of identified.
- [Radarr](docs/radarr.md): the same kinds for movies and their collections.
- [Composing with kro](docs/composing-with-kro.md): group kbridge resources into one API, pass outputs between them and order their creation.

## Contributing

[Contributing](docs/contributing.md) covers the build from source, the checks, the Helm chart, the site and the releases. [Writing a provider](docs/writing-a-provider.md) describes a new API step by step.

## License

kbridge is licensed under the [Apache License 2.0](LICENSE). The copyright notice is in [NOTICE](NOTICE).
