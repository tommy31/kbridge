# kbridge

kbridge is a single, generic Kubernetes controller that manages objects in external HTTP APIs from custom resources. A YAML descriptor describes each resource kind: the CRD schema, the HTTP calls that read, create, update and delete the external object, and the projection of the API response back into the spec shape. Adding a provider or a resource kind needs no Go code.

Documentation: [kbridge.no-sla.site](https://kbridge.no-sla.site).

kbridge detects drift: on every sync it compares the external object with the spec, then reapplies the spec, raises an alert, or ignores the difference, as the resource's drift policy says.

Status: early development. The Cloudflare R2 bucket, DNS record and Secrets Store secret descriptors have run against the real Cloudflare API. The AWS S3 bucket and Proxmox VE storage descriptors pass the integration tests against API fakes, and have not run against the real APIs yet. The Proxmox VE virtual machine descriptor has run against a real Proxmox VE 9.2 node for a guest with an ISO and an empty disk: created, updated, reverted after a change in the web interface, and deleted. The UniFi DNS record descriptor has run against a real UDM Pro for A records; the UniFi network, zone, policy and list descriptors have run against a real UDM Pro for create, update, drift and delete. The Home Assistant descriptors have listed and read the objects of a real instance, and the TrueNAS dataset descriptor has adopted datasets of a real system; their creates, updates and deletes passed scripted test cases only. The Sonarr and Radarr descriptors follow the API specification and the source code of both applications, and passed scripted test cases only: they have not run against a real instance yet.

## How it works

1. `kbridge gen` turns the descriptors into CRDs and RBAC.
2. `kbridge run` starts one controller per enabled resource kind.
3. For each custom resource, the controller resolves its `ProviderConfig` and credentials, reads the external object, creates it when absent, compares it with `spec.forProvider`, and calls the update operation for the fields that differ.
4. The result goes to `status`: conditions `Ready` and `Synced`, and the observed state in `status.atProvider`. Drift also produces Kubernetes events, log lines and Prometheus metrics.

## Quick start

Build and validate the shipped descriptors:

```bash
make build
./bin/kbridge validate --descriptors providers
```

Output:

```text
aws/s3-bucket                    Bucket.s3.aws.kbridge.io/v1alpha1
cloudflare/dns-record            Record.dns.cloudflare.kbridge.io/v1alpha1
cloudflare/r2-bucket             Bucket.r2.cloudflare.kbridge.io/v1alpha1
cloudflare/secrets-store-secret  StoreSecret.secretsstore.cloudflare.kbridge.io/v1alpha1
home-assistant/automation        Automation.automation.homeassistant.kbridge.io/v1alpha1
home-assistant/scene             Scene.automation.homeassistant.kbridge.io/v1alpha1
home-assistant/script            Script.automation.homeassistant.kbridge.io/v1alpha1
proxmox/storage                  Storage.storage.proxmox.kbridge.io/v1alpha1
proxmox/virtual-machine          VirtualMachine.compute.proxmox.kbridge.io/v1alpha1
radarr/auto-tagging              AutoTagging.integration.radarr.kbridge.io/v1alpha1
radarr/collection                Collection.library.radarr.kbridge.io/v1alpha1
radarr/custom-format             CustomFormat.profile.radarr.kbridge.io/v1alpha1
radarr/delay-profile             DelayProfile.profile.radarr.kbridge.io/v1alpha1
radarr/download-client           DownloadClient.integration.radarr.kbridge.io/v1alpha1
radarr/download-client-config    DownloadClientConfig.config.radarr.kbridge.io/v1alpha1
radarr/host-config               HostConfig.config.radarr.kbridge.io/v1alpha1
radarr/import-list               ImportList.integration.radarr.kbridge.io/v1alpha1
radarr/import-list-config        ImportListConfig.config.radarr.kbridge.io/v1alpha1
radarr/import-list-exclusion     ImportListExclusion.integration.radarr.kbridge.io/v1alpha1
radarr/indexer                   Indexer.integration.radarr.kbridge.io/v1alpha1
radarr/indexer-config            IndexerConfig.config.radarr.kbridge.io/v1alpha1
radarr/media-management-config   MediaManagementConfig.config.radarr.kbridge.io/v1alpha1
radarr/metadata                  Metadata.integration.radarr.kbridge.io/v1alpha1
radarr/metadata-config           MetadataConfig.config.radarr.kbridge.io/v1alpha1
radarr/movie                     Movie.library.radarr.kbridge.io/v1alpha1
radarr/naming-config             NamingConfig.config.radarr.kbridge.io/v1alpha1
radarr/notification              Notification.integration.radarr.kbridge.io/v1alpha1
radarr/quality-definition        QualityDefinition.profile.radarr.kbridge.io/v1alpha1
radarr/quality-profile           QualityProfile.profile.radarr.kbridge.io/v1alpha1
radarr/release-profile           ReleaseProfile.profile.radarr.kbridge.io/v1alpha1
radarr/remote-path-mapping       RemotePathMapping.integration.radarr.kbridge.io/v1alpha1
radarr/root-folder               RootFolder.config.radarr.kbridge.io/v1alpha1
radarr/tag                       Tag.config.radarr.kbridge.io/v1alpha1
radarr/ui-config                 UIConfig.config.radarr.kbridge.io/v1alpha1
sonarr/auto-tagging              AutoTagging.integration.sonarr.kbridge.io/v1alpha1
sonarr/custom-format             CustomFormat.profile.sonarr.kbridge.io/v1alpha1
sonarr/delay-profile             DelayProfile.profile.sonarr.kbridge.io/v1alpha1
sonarr/download-client           DownloadClient.integration.sonarr.kbridge.io/v1alpha1
sonarr/download-client-config    DownloadClientConfig.config.sonarr.kbridge.io/v1alpha1
sonarr/host-config               HostConfig.config.sonarr.kbridge.io/v1alpha1
sonarr/import-list               ImportList.integration.sonarr.kbridge.io/v1alpha1
sonarr/import-list-config        ImportListConfig.config.sonarr.kbridge.io/v1alpha1
sonarr/import-list-exclusion     ImportListExclusion.integration.sonarr.kbridge.io/v1alpha1
sonarr/indexer                   Indexer.integration.sonarr.kbridge.io/v1alpha1
sonarr/indexer-config            IndexerConfig.config.sonarr.kbridge.io/v1alpha1
sonarr/media-management-config   MediaManagementConfig.config.sonarr.kbridge.io/v1alpha1
sonarr/metadata                  Metadata.integration.sonarr.kbridge.io/v1alpha1
sonarr/naming-config             NamingConfig.config.sonarr.kbridge.io/v1alpha1
sonarr/notification              Notification.integration.sonarr.kbridge.io/v1alpha1
sonarr/quality-definition        QualityDefinition.profile.sonarr.kbridge.io/v1alpha1
sonarr/quality-profile           QualityProfile.profile.sonarr.kbridge.io/v1alpha1
sonarr/release-profile           ReleaseProfile.profile.sonarr.kbridge.io/v1alpha1
sonarr/remote-path-mapping       RemotePathMapping.integration.sonarr.kbridge.io/v1alpha1
sonarr/root-folder               RootFolder.config.sonarr.kbridge.io/v1alpha1
sonarr/series                    Series.library.sonarr.kbridge.io/v1alpha1
sonarr/tag                       Tag.config.sonarr.kbridge.io/v1alpha1
sonarr/ui-config                 UIConfig.config.sonarr.kbridge.io/v1alpha1
truenas/dataset                  Dataset.storage.truenas.kbridge.io/v1alpha1
truenas/nfs-share                NFSShare.sharing.truenas.kbridge.io/v1alpha1
truenas/smb-share                SMBShare.sharing.truenas.kbridge.io/v1alpha1
truenas/snapshot-task            SnapshotTask.storage.truenas.kbridge.io/v1alpha1
unifi/dns-record                 Record.dns.unifi.kbridge.io/v1alpha1
unifi/firewall-policy            Policy.firewall.unifi.kbridge.io/v1alpha1
unifi/firewall-zone              Zone.firewall.unifi.kbridge.io/v1alpha1
unifi/network                    Network.network.unifi.kbridge.io/v1alpha1
unifi/traffic-matching-list      TrafficMatchingList.firewall.unifi.kbridge.io/v1alpha1
66 resource(s) valid
```

The image embeds the `providers/` directory. The CI publishes it to `ghcr.io/tommy31/kbridge` (see [Continuous integration](#continuous-integration)), and `deploy/kustomization.yaml` points to it. To use your own build, push it and change `newName` and `newTag` under `images` in that file:

```bash
docker build -t <registry>/kbridge:0.1.0 .
docker push <registry>/kbridge:0.1.0
```

Install the namespace, CRDs, RBAC and controller:

```bash
kubectl apply -k deploy
```

Or install the published chart, which needs no checkout: see [Installing kbridge with Helm](docs/helm.md).

Store the AWS credentials in the controller namespace, without putting them on the command line:

```bash
# The access key pair goes in the controller namespace, under the Secret that the ProviderConfig names.
read -rs AWS_ACCESS_KEY_ID
read -rs AWS_SECRET_ACCESS_KEY
kubectl -n kbridge create secret generic aws-credentials \
  --from-file=accessKeyId=<(printf '%s' "$AWS_ACCESS_KEY_ID") \
  --from-file=secretAccessKey=<(printf '%s' "$AWS_SECRET_ACCESS_KEY")
unset AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY
```

Create a `ProviderConfig` and a bucket:

```bash
kubectl apply -f docs/examples/providerconfig-aws.yaml
kubectl apply -f docs/examples/s3-bucket.yaml
kubectl -n web get buckets.s3.aws.kbridge.io
```

`docs/examples/` also holds an IRSA `ProviderConfig` and the Cloudflare R2, Proxmox VE, UniFi, Home Assistant, TrueNAS, Sonarr and Radarr equivalents. The last six are self-hosted: see [Self-hosted APIs](docs/operating.md#self-hosted-apis) first. The test suite validates every example against the generated CRDs.

## Commands

Exit codes: `0` on success, `1` for invalid descriptors, flags or runtime errors, `2` for a missing or unknown command.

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

Prints the CRDs, `ClusterRole`, `Role` and bindings the enabled resources need, as YAML documents on stdout. `make manifests` writes the output for the shipped providers to `deploy/generated.yaml`, and the RBAC of the web interface to `deploy/ui/rbac.yaml`; a test fails when either file is stale.

| Flag | Required | Default | Description |
|---|---|---|---|
| `--descriptors` | yes | | As for `validate`. |
| `--resources` | no | all | As for `validate`. |
| `--namespace` | no | `kbridge` | Namespace the controller runs in. The `Role` (Secrets, leases, events) is created there. |
| `--service-account` | no | `kbridge` | Service account the controller runs as. |
| `--ui` | no | `false` | Print the read-only `ClusterRole` and binding of [`kbridge ui`](#kbridge-ui) instead. |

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

Lists the managed resources of a cluster, of every kind whose CRD kbridge generated. It runs on a workstation: it reads the kubeconfig as `kubectl` does, needs no descriptor, and only reads the cluster.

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

Lists the `ProviderConfig`s of a cluster: what each one reaches, and the namespaces that may use it. It reads the cluster as `kbridge list` does, and never reads a Secret.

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

### `kbridge ui`

Serves a read-only web page that shows the state of every managed resource, and compares its declared and observed fields. It reads the cluster as `kbridge list` does. See [Web interface](docs/ui.md).

| Flag | Required | Default | Description |
|---|---|---|---|
| `--kubeconfig` | no | `KUBECONFIG`, then `~/.kube/config` | Kubeconfig file. |
| `--context` | no | current context | Kubeconfig context. |
| `--addr` | no | `127.0.0.1:8090` | Address to listen on. The interface has no login: anywhere but on a loopback address, put it behind a proxy that authenticates. |
| `--map` | no | `false` | Add the [map of the cluster](docs/ui.md#map): the dependencies between the workloads, and the active incidents. |
| `--probe` | no | `false` | With `--map`, [measure](docs/ui.md#measures) which services are interrupted: each route gets a GET request. |

```bash
./bin/kbridge ui
```

## Documentation

- [Installing kbridge with Helm](docs/helm.md): the chart, its values, and how it handles the CRDs.
- [Operating kbridge](docs/operating.md): `ProviderConfig`, credentials, managed resource fields, status, drift, adoption, deletion, metrics.
- [Discovering existing objects](docs/discovery.md): create the managed resources of objects that already exist, once or continuously.
- [Web interface](docs/ui.md): see the managed resources and their drift in a browser, on a workstation or in the cluster.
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

## Development

Requirements: Go 1.26 (the `go` command downloads it when `GOTOOLCHAIN=auto`). Lint and envtest tools run through `go run` at pinned versions. `make check` also needs `node` for the tests of the site Worker and `helm` for those of the chart.

```bash
make check   # fmt, vet, lint, tests with the race detector, coverage >= 85 %
```

`make test` runs the Go tests, which include the `ResourceTest` cases of every shipped descriptor. It downloads the Kubernetes API server binaries for envtest and fails if it cannot. The controller integration tests run the shipped descriptors against fake S3, R2, Cloudflare DNS, Secrets Store and Proxmox VE APIs, and against a fake API that assigns identifiers on create. They need no cloud account and touch no cluster.

### Site

`sh site/build.sh` builds the site into `site/public`. On Linux, such as in the CI, it downloads the Hugo version pinned in the script and checks its checksum, so no build setting decides the version; elsewhere it uses the `hugo` of your `PATH`, which must satisfy `module.hugoVersion` in `site/hugo.toml`. To change the version, edit `HUGO_VERSION` and the two checksums of the script, which `hugo_<version>_checksums.txt` of the Hugo release gives.

### Site deployment

The site is a Cloudflare Worker that serves static assets. `wrangler.jsonc` declares two environments, and the CI deploys them with Wrangler:

| Git event | Environment | Worker | Domain |
|---|---|---|---|
| Push on `main` | `main` | `kbridge-main` | [main.kbridge.no-sla.site](https://main.kbridge.no-sla.site) |
| New `v*` tag on a commit of `main` | `production` | `kbridge` | [kbridge.no-sla.site](https://kbridge.no-sla.site) |
| Other branch, pull request | none | none | none |

Each environment is its own Worker with its own custom domain. The site has no binding (KV, D1, R2, Durable Object, variable or secret), so the two Workers share nothing. A binding added later goes under `env.main` and `env.production` in `wrangler.jsonc`, with one resource per environment: Wrangler does not inherit bindings from the top level.

The rules of a deploy:

- `check` must pass first: a failed test or lint blocks the deploy.
- A push on `main` never changes production.
- A tag deploys production only when it is new and its commit is in the history of `main`. A moved tag deploys nothing, and a deleted tag starts no run.
- A pre-release tag such as `v1.2.3-RC1` also deploys production, because it matches `v*`.
- Two deploys of one environment never run together: the second waits for the first.
- `wrangler.jsonc` names no Worker at the top level, so `wrangler deploy` without `--env` fails in the CI instead of reaching production.

#### Configuration

In GitHub, under Settings, Environments, create `main` and `production`. Each one holds two secrets:

| Secret | Value |
|---|---|
| `CLOUDFLARE_API_TOKEN` | An API token made from the "Edit Cloudflare Workers" template, limited to the account and to the `no-sla.site` zone. |
| `CLOUDFLARE_ACCOUNT_ID` | The ID of the account, which `npx wrangler whoami` shows. |

Under "Deployment branches and tags", allow only the branch `main` for `main` and only the tags `v*` for `production`. Required reviewers on `production` add an approval before each release.

In Cloudflare:

- Disconnect Workers Builds from the `kbridge` Worker (Settings, Builds, Disconnect). Otherwise every push on `main` still deploys production, and every other branch still gets a preview.
- Nothing is created by hand. The first push on `main` creates the `kbridge-main` Worker and its custom domain. The deploy fails if a DNS record already exists for `main.kbridge.no-sla.site`: delete that record first.
- The `kbridge` Worker and its custom domain stay as they are.

#### Release

Tag a commit of `main`, as for the image and the chart:

```bash
git tag v1.0.0
git push origin v1.0.0
```

#### Rollback

To bring production back to the previous release at once, roll the Worker back to an earlier version, with a token that can edit Workers:

```bash
npx wrangler deployments list --env production
npx wrangler rollback <version-id> --env production --message "Roll back v1.0.0"
```

The Deployments page of the Worker in the Cloudflare dashboard does the same. Then revert the faulty commit on `main` and tag a new version, so that the next release does not bring the fault back. Do not move or reuse the tag: the CI ignores a moved tag.

For the `main` environment, revert the commit on `main` and push: the CI deploys the result.

### Continuous integration

`.github/workflows/ci.yml` runs on every pull request, on `main` and on `v*` tags:

1. `check`, on every run: formatting, then `make vet lint cover test-worker test-release-notes test-chart`.
2. `site-main`, on `main` only, and `site-production`, on new `v*` tags only: deploy the site, as [Site deployment](#site-deployment) describes.
3. `image`, on `v*` tags only: builds the image and fails on fixed `CRITICAL` or `HIGH` vulnerabilities found by Trivy, then builds it for `linux/amd64` and `linux/arm64` with an SBOM and provenance and publishes it to `ghcr.io/tommy31/kbridge`. Pull requests and `main` build no image.
4. `chart`, after `image`: packages `charts/kbridge` at the version of the tag and publishes it to `oci://ghcr.io/tommy31/charts/kbridge`.
5. `release`, after `image` and `chart`: publishes a GitHub release for the tag, with a note generated from the commits since the previous release.

| Tag | Image tags |
|---|---|
| `v1.2.3` | `1.2.3`, `1.2`, `latest`, `sha-<commit>` |
| `v1.2.3-RC1.<commit>` (pre-release) | `1.2.3-RC1.<commit>`, `sha-<commit>` |

To release a version, tag a commit of `main`:

```bash
git tag v0.1.0
git push origin v0.1.0
```

#### Release notes

`.github/release-notes.sh` writes the note from the commit subjects, which follow [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/). A note names the image and the chart, then lists the commits in these sections:

| Section | Commits |
|---|---|
| Breaking changes | any type followed by `!`, such as `feat!:` |
| Features | `feat` |
| Fixes | `fix` |
| Performance | `perf` |
| Documentation | `docs` |
| Dependencies | `chore(deps)` |

Other commits (`chore`, `ci`, `refactor`, `style`, `test`) and merge commits are left out. A scope, as in `fix(unifi):`, starts the line in bold. A breaking change is read from the `!` only: a `BREAKING CHANGE:` footer is not.

A release such as `v1.2.3` lists the commits since the previous release, including those of its pre-releases. A pre-release such as `v1.2.3-RC1` lists the commits since the previous tag, and is published as a GitHub pre-release.

To read the note of a tag before or after it is pushed:

```bash
GITHUB_REPOSITORY=tommy31/kbridge sh .github/release-notes.sh v0.6.0
```

To edit a published note, or to publish the note of a tag that predates this job:

```bash
gh release edit v0.6.0 --notes-file notes.md
GITHUB_REPOSITORY=tommy31/kbridge sh .github/release-notes.sh v0.6.0 | gh release create v0.6.0 --verify-tag --title v0.6.0 --notes-file -
```

Dependabot proposes weekly updates of Go modules, actions and base images. Actions are pinned by commit.

## License

kbridge is licensed under the [Apache License 2.0](LICENSE). The copyright notice is in [NOTICE](NOTICE).
