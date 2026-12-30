# Contributing

This page is for people who work on kbridge itself : building it, running its checks, changing the chart or the site, and releasing a version. To describe a new API, read [Writing a provider](writing-a-provider.md).

## Build from source

Build and validate the shipped descriptors :

```bash
make build
./bin/kbridge validate --descriptors providers
```

Output :

```text
aws/s3-bucket                        Bucket.s3.aws.kbridge.io/v1alpha1
cloudflare/dns-record                Record.dns.cloudflare.kbridge.io/v1alpha1
cloudflare/r2-bucket                 Bucket.r2.cloudflare.kbridge.io/v1alpha1
cloudflare/secrets-store-secret      StoreSecret.secretsstore.cloudflare.kbridge.io/v1alpha1
github/directory                     Directory.content.github.kbridge.io/v1alpha1
holyarrs/alert                       Alert.integration.holyarrs.kbridge.io/v1alpha1
holyarrs/alert-config                AlertConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/ask-config                  AskConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/backup-config               BackupConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/default-track-config        DefaultTrackConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/downloader                  Downloader.integration.holyarrs.kbridge.io/v1alpha1
holyarrs/downloader-config           DownloaderConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/file-config                 FileConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/followed-group              FollowedGroup.integration.holyarrs.kbridge.io/v1alpha1
holyarrs/health-config               HealthConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/import                      Import.migrate.holyarrs.kbridge.io/v1alpha1
holyarrs/import-folder-config        ImportFolderConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/ip-check-config             IPCheckConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/library-folder              LibraryFolder.library.holyarrs.kbridge.io/v1alpha1
holyarrs/media-server                MediaServer.integration.holyarrs.kbridge.io/v1alpha1
holyarrs/metadata-config             MetadataConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/music-config                MusicConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/naming-config               NamingConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/old-app-api-config          OldAppAPIConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/outside-list                OutsideList.integration.holyarrs.kbridge.io/v1alpha1
holyarrs/own-trait                   OwnTrait.profile.holyarrs.kbridge.io/v1alpha1
holyarrs/pick-rules                  PickRuleSet.profile.holyarrs.kbridge.io/v1alpha1
holyarrs/plex-artwork-config         PlexArtworkConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/plex-label-config           PlexLabelConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/proxy-config                ProxyConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/release-gate-config         ReleaseGateConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/schedule                    Schedule.config.holyarrs.kbridge.io/v1alpha1
holyarrs/search-config               SearchConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/show-config                 ShowConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/side-file-config            SideFileConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/sign-in-config              SignInConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/source                      Source.integration.holyarrs.kbridge.io/v1alpha1
holyarrs/storage-group               StorageGroup.library.holyarrs.kbridge.io/v1alpha1
holyarrs/storage-group-config        StorageGroupConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/subtitle-config             SubtitleConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/subtitle-site               SubtitleSite.integration.holyarrs.kbridge.io/v1alpha1
holyarrs/subtitle-translator-config  SubtitleTranslatorConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/theme-config                ThemeConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/title-default-config        TitleDefaultConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/trailer-config              TrailerConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/ui-config                   UIConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/watch-history-config        WatchHistoryConfig.config.holyarrs.kbridge.io/v1alpha1
holyarrs/wetrakr-config              WeTrakrConfig.config.holyarrs.kbridge.io/v1alpha1
home-assistant/automation            Automation.automation.homeassistant.kbridge.io/v1alpha1
home-assistant/scene                 Scene.automation.homeassistant.kbridge.io/v1alpha1
home-assistant/script                Script.automation.homeassistant.kbridge.io/v1alpha1
proxmox/storage                      Storage.storage.proxmox.kbridge.io/v1alpha1
proxmox/virtual-machine              VirtualMachine.compute.proxmox.kbridge.io/v1alpha1
qbittorrent/preferences              Preferences.config.qbittorrent.kbridge.io/v1alpha1
radarr/auto-tagging                  AutoTagging.integration.radarr.kbridge.io/v1alpha1
radarr/collection                    Collection.library.radarr.kbridge.io/v1alpha1
radarr/custom-format                 CustomFormat.profile.radarr.kbridge.io/v1alpha1
radarr/delay-profile                 DelayProfile.profile.radarr.kbridge.io/v1alpha1
radarr/download-client               DownloadClient.integration.radarr.kbridge.io/v1alpha1
radarr/download-client-config        DownloadClientConfig.config.radarr.kbridge.io/v1alpha1
radarr/host-config                   HostConfig.config.radarr.kbridge.io/v1alpha1
radarr/import-list                   ImportList.integration.radarr.kbridge.io/v1alpha1
radarr/import-list-config            ImportListConfig.config.radarr.kbridge.io/v1alpha1
radarr/import-list-exclusion         ImportListExclusion.integration.radarr.kbridge.io/v1alpha1
radarr/indexer                       Indexer.integration.radarr.kbridge.io/v1alpha1
radarr/indexer-config                IndexerConfig.config.radarr.kbridge.io/v1alpha1
radarr/media-management-config       MediaManagementConfig.config.radarr.kbridge.io/v1alpha1
radarr/metadata                      Metadata.integration.radarr.kbridge.io/v1alpha1
radarr/metadata-config               MetadataConfig.config.radarr.kbridge.io/v1alpha1
radarr/movie                         Movie.library.radarr.kbridge.io/v1alpha1
radarr/naming-config                 NamingConfig.config.radarr.kbridge.io/v1alpha1
radarr/notification                  Notification.integration.radarr.kbridge.io/v1alpha1
radarr/quality-definition            QualityDefinition.profile.radarr.kbridge.io/v1alpha1
radarr/quality-profile               QualityProfile.profile.radarr.kbridge.io/v1alpha1
radarr/release-profile               ReleaseProfile.profile.radarr.kbridge.io/v1alpha1
radarr/remote-path-mapping           RemotePathMapping.integration.radarr.kbridge.io/v1alpha1
radarr/root-folder                   RootFolder.config.radarr.kbridge.io/v1alpha1
radarr/tag                           Tag.config.radarr.kbridge.io/v1alpha1
radarr/ui-config                     UIConfig.config.radarr.kbridge.io/v1alpha1
sonarr/auto-tagging                  AutoTagging.integration.sonarr.kbridge.io/v1alpha1
sonarr/custom-format                 CustomFormat.profile.sonarr.kbridge.io/v1alpha1
sonarr/delay-profile                 DelayProfile.profile.sonarr.kbridge.io/v1alpha1
sonarr/download-client               DownloadClient.integration.sonarr.kbridge.io/v1alpha1
sonarr/download-client-config        DownloadClientConfig.config.sonarr.kbridge.io/v1alpha1
sonarr/host-config                   HostConfig.config.sonarr.kbridge.io/v1alpha1
sonarr/import-list                   ImportList.integration.sonarr.kbridge.io/v1alpha1
sonarr/import-list-config            ImportListConfig.config.sonarr.kbridge.io/v1alpha1
sonarr/import-list-exclusion         ImportListExclusion.integration.sonarr.kbridge.io/v1alpha1
sonarr/indexer                       Indexer.integration.sonarr.kbridge.io/v1alpha1
sonarr/indexer-config                IndexerConfig.config.sonarr.kbridge.io/v1alpha1
sonarr/media-management-config       MediaManagementConfig.config.sonarr.kbridge.io/v1alpha1
sonarr/metadata                      Metadata.integration.sonarr.kbridge.io/v1alpha1
sonarr/naming-config                 NamingConfig.config.sonarr.kbridge.io/v1alpha1
sonarr/notification                  Notification.integration.sonarr.kbridge.io/v1alpha1
sonarr/quality-definition            QualityDefinition.profile.sonarr.kbridge.io/v1alpha1
sonarr/quality-profile               QualityProfile.profile.sonarr.kbridge.io/v1alpha1
sonarr/release-profile               ReleaseProfile.profile.sonarr.kbridge.io/v1alpha1
sonarr/remote-path-mapping           RemotePathMapping.integration.sonarr.kbridge.io/v1alpha1
sonarr/root-folder                   RootFolder.config.sonarr.kbridge.io/v1alpha1
sonarr/series                        Series.library.sonarr.kbridge.io/v1alpha1
sonarr/tag                           Tag.config.sonarr.kbridge.io/v1alpha1
sonarr/ui-config                     UIConfig.config.sonarr.kbridge.io/v1alpha1
truenas/dataset                      Dataset.storage.truenas.kbridge.io/v1alpha1
truenas/nfs-share                    NFSShare.sharing.truenas.kbridge.io/v1alpha1
truenas/smb-share                    SMBShare.sharing.truenas.kbridge.io/v1alpha1
truenas/snapshot-task                SnapshotTask.storage.truenas.kbridge.io/v1alpha1
unifi/acl-rule                       Rule.acl.unifi.kbridge.io/v1alpha1
unifi/dns-record                     Record.dns.unifi.kbridge.io/v1alpha1
unifi/firewall-policy                Policy.firewall.unifi.kbridge.io/v1alpha1
unifi/firewall-zone                  Zone.firewall.unifi.kbridge.io/v1alpha1
unifi/network                        Network.network.unifi.kbridge.io/v1alpha1
unifi/port-forward                   PortForward.nat.unifi.kbridge.io/v1alpha1
unifi/traffic-matching-list          TrafficMatchingList.firewall.unifi.kbridge.io/v1alpha1
113 resource(s) valid
```

The image embeds the `providers/` directory. The CI publishes it to `ghcr.io/tommy31/kbridge` (see [Continuous integration](#continuous-integration)), and `deploy/kustomization.yaml` points to it. To use your own build, push it and change `newName` and `newTag` under `images` in that file :

```bash
docker build -t <registry>/kbridge:0.1.0 .
docker push <registry>/kbridge:0.1.0
```

Install the namespace, CRDs, RBAC and controller :

```bash
kubectl apply -k deploy
```

## Checks

Requirements : Go 1.26 (the `go` command downloads it when `GOTOOLCHAIN=auto`). Lint and envtest tools run through `go run` at pinned versions. `make check` also needs `node` for the tests of the site Worker and `helm` for those of the chart.

```bash
make check   # fmt, vet, lint, tests with the race detector, coverage >= 85 %
```

`make test` runs the Go tests, which include the `ResourceTest` cases of every shipped descriptor. It downloads the Kubernetes API server binaries for envtest and fails if it cannot. The controller integration tests run the shipped descriptors against fake S3, R2, Cloudflare DNS, Secrets Store and Proxmox VE APIs, and against a fake API that assigns identifiers on create. They need no cloud account and touch no cluster.

`make bench` runs the benchmarks of the internal packages with their allocation counts. It is not part of `make check`, and its numbers depend on the machine, so compare runs made on the same one.

`make load` runs the load scenarios of `internal/loadtest` on envtest, against a fake provider API. `LOAD_ARGS` takes their flags, such as `make load LOAD_ARGS="-objects=1000 -scenario=create,drift -out=load.json"`. The report gives the convergence time, the request rates and the Kubernetes requests of each scenario. The controller, the API server and the fake API share one machine, so read its CPU and memory figures as indications.

## Site

`sh site/build.sh` builds the site into `site/public`. On Linux, such as in the CI, it downloads the Hugo version pinned in the script and checks its checksum, so no build setting decides the version; elsewhere it uses the `hugo` of your `PATH`, which must satisfy `module.hugoVersion` in `site/hugo.toml`. To change the version, edit `HUGO_VERSION` and the two checksums of the script, which `hugo_<version>_checksums.txt` of the Hugo release gives.

## Site deployment

The site is a Cloudflare Worker that serves static assets. `wrangler.jsonc` declares two environments, and the CI deploys them with Wrangler :

| Git event | Environment | Worker | Domain |
|---|---|---|---|
| Push on `main` | `main` | `kbridge-main` | [main.kbridge.no-sla.site](https://main.kbridge.no-sla.site) |
| New `v*` tag on a commit of `main` | `production` | `kbridge` | [kbridge.no-sla.site](https://kbridge.no-sla.site) |
| Other branch, pull request | none | none | none |

Each environment is its own Worker with its own custom domain. The site has no binding (KV, D1, R2, Durable Object, variable or secret), so the two Workers share nothing. A binding added later goes under `env.main` and `env.production` in `wrangler.jsonc`, with one resource per environment : Wrangler does not inherit bindings from the top level.

The rules of a deploy :

- `check` must pass first : a failed test or lint blocks the deploy.
- A push on `main` never changes production.
- A tag deploys production only when it is new and its commit is in the history of `main`. A moved tag deploys nothing, and a deleted tag starts no run.
- A pre-release tag such as `v1.2.3-RC1` also deploys production, because it matches `v*`.
- Two deploys of one environment never run together : the second waits for the first.
- `wrangler.jsonc` names no Worker at the top level, so `wrangler deploy` without `--env` fails in the CI instead of reaching production.

### Configuration

In GitHub, under Settings, Environments, create `main` and `production`. Each one holds two secrets :

| Secret | Value |
|---|---|
| `CLOUDFLARE_API_TOKEN` | An API token made from the "Edit Cloudflare Workers" template, limited to the account and to the `no-sla.site` zone. |
| `CLOUDFLARE_ACCOUNT_ID` | The ID of the account, which `npx wrangler whoami` shows. |

Under "Deployment branches and tags", allow only the branch `main` for `main` and only the tags `v*` for `production`. Required reviewers on `production` add an approval before each release.

In Cloudflare :

- Disconnect Workers Builds from the `kbridge` Worker (Settings, Builds, Disconnect). Otherwise every push on `main` still deploys production, and every other branch still gets a preview.
- Nothing is created by hand. The first push on `main` creates the `kbridge-main` Worker and its custom domain. The deploy fails if a DNS record already exists for `main.kbridge.no-sla.site` : delete that record first.
- Leave the `kbridge` Worker and its custom domain unchanged.

### Release

Tag a commit of `main`, as for the image and the chart :

```bash
git tag v1.0.0
git push origin v1.0.0
```

### Rollback

To bring production back to the previous release at once, roll the Worker back to an earlier version, with a token that can edit Workers :

```bash
npx wrangler deployments list --env production
npx wrangler rollback <version-id> --env production --message "Roll back v1.0.0"
```

The Deployments page of the Worker in the Cloudflare dashboard does the same. Then revert the faulty commit on `main` and tag a new version, so that the next release does not bring the fault back. Do not move or reuse the tag : the CI ignores a moved tag.

For the `main` environment, revert the commit on `main` and push : the CI deploys the result.

## Continuous integration

`.github/workflows/ci.yml` runs on every pull request, on `main` and on `v*` tags :

1. `check`, on every run. Its steps depend on the paths that the change touches :
   - A change under `site/` or of `wrangler.jsonc` runs the site checks only : the tests of the Worker and a build of the site.
   - A change of the Go code, the chart or the deployment files runs the code checks only : formatting, then `make vet lint cover test-release-notes test-changes test-chart`.
   - A change under `docs/` or of `README.md` runs the site checks and `make test-docs`, the tests that compare the pages with the examples.
   - A change under `providers/` or `.github/`, or of the `Makefile`, runs the code checks and the site checks, and so does a `v*` tag.
2. `site-main`, on `main` only and when the push changes what the site shows, and `site-production`, on new `v*` tags only : deploy the site, as [Site deployment](#site-deployment) describes.
3. `image`, on `v*` tags only : builds the image and fails on fixed `CRITICAL` or `HIGH` vulnerabilities found by Trivy, then builds it for `linux/amd64` and `linux/arm64` with an SBOM and provenance and publishes it to `ghcr.io/tommy31/kbridge`. Pull requests and `main` build no image.
4. `chart`, after `image` : packages `charts/kbridge` at the version of the tag and publishes it to `oci://ghcr.io/tommy31/charts/kbridge`.
5. `release`, after `image` and `chart` : publishes a GitHub release for the tag, with a note generated from the commits since the previous release.

| Tag | Image tags |
|---|---|
| `v1.2.3` | `1.2.3`, `1.2`, `latest`, `sha-<commit>` |
| `v1.2.3-RC1.<commit>` (pre-release) | `1.2.3-RC1.<commit>`, `sha-<commit>` |

To release a version, tag a commit of `main` :

```bash
git tag v0.1.0
git push origin v0.1.0
```

### Release notes

`.github/release-notes.sh` writes the note from the commit subjects, which follow [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/). A note names the image and the chart, then lists the commits in these sections :

| Section | Commits |
|---|---|
| Breaking changes | any type followed by `!`, such as `feat!:` |
| Features | `feat` |
| Fixes | `fix` |
| Performance | `perf` |
| Documentation | `docs` |
| Dependencies | `chore(deps)` |

Other commits (`chore`, `ci`, `refactor`, `style`, `test`) and merge commits are left out. A scope, as in `fix(unifi):`, starts the line in bold. A breaking change is read from the `!` only : a `BREAKING CHANGE:` footer is not.

A release such as `v1.2.3` lists the commits since the previous release, including those of its pre-releases. A pre-release such as `v1.2.3-RC1` lists the commits since the previous tag, and is published as a GitHub pre-release.

To read the note of a tag before or after it is pushed :

```bash
GITHUB_REPOSITORY=tommy31/kbridge sh .github/release-notes.sh v0.6.0
```

To edit a published note, or to publish the note of a tag that predates this job :

```bash
gh release edit v0.6.0 --notes-file notes.md
GITHUB_REPOSITORY=tommy31/kbridge sh .github/release-notes.sh v0.6.0 | gh release create v0.6.0 --verify-tag --title v0.6.0 --notes-file -
```

Dependabot proposes weekly updates of Go modules, actions and base images. Actions are pinned by commit.

## The Helm chart

The chart in `charts/kbridge` has the version `0.0.0`, for which no image exists : set `image.tag`.

```bash
helm install kbridge charts/kbridge --namespace kbridge --create-namespace --set image.tag=0.8.0
```

`charts/kbridge/files/generated.yaml` is the output of `kbridge gen`. `make manifests` writes it together with `deploy/generated.yaml`, and a test fails when either is stale. The chart reads the file as data : it moves the RBAC to the namespace and the service account of the release, and adds the keep policy to the CRDs.

`make test-chart` lints the chart and renders it with the values that change its manifests. It needs `helm`.
