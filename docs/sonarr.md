# Sonarr

The `sonarr` provider manages a Sonarr instance : its settings, its indexers, download clients and other integrations, its profiles and custom formats, and the series of its library.

The descriptors use the API v3 of Sonarr.

The [`radarr` provider](radarr.md) has the same kinds under the same names, with the same fields wherever the two APIs agree.

## Setup

These five steps go from the chart to a first tag. Replace the example values with yours before you paste each block.

### 1. Install the provider

The chart installs the CRDs and the controllers of the providers that `providers` lists. On a release that already runs, name every provider you use : the value replaces the list.

```bash
helm upgrade --install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.10.1 \
  --namespace kbridge --create-namespace --set 'providers={sonarr}'
```

[Installing with Helm](helm.md) has the other values.

### 2. Store the credentials

The API key goes in a Secret of the controller namespace.

```bash
# The API key goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs SONARR_KEY
printf '%s' "$SONARR_KEY" | kubectl -n kbridge create secret generic sonarr-api-key --from-file=value=/dev/stdin
unset SONARR_KEY
```

### 3. Create the ProviderConfig

The `ProviderConfig` names the Secret, and `allowedNamespaces` lists the namespaces whose resources may use it. Save this file, set its values, then apply it with `kubectl apply -f` :

```yaml
# The endpoint is the HTTPS address of Sonarr followed by /api/v3.
# The API key comes from the Secret kbridge/sonarr-api-key (key value).
apiVersion: kbridge.io/v1alpha1
kind: ProviderConfig
metadata:
  name: sonarr
spec:
  provider: sonarr
  allowedNamespaces: [web]
  endpoint: https://sonarr.example.internal/api/v3
  credentials:
    source: Secret
    secretRef:
      name: sonarr-api-key
```

### 4. Create a first tag

The namespace must be one that the `ProviderConfig` allows.

```bash
kubectl create namespace web
```

Save this manifest as `sonarr-tag.yaml`, with your own values :

```yaml
# The other kinds name this tag by its label.
apiVersion: config.sonarr.kbridge.io/v1alpha1
kind: Tag
metadata:
  name: kids
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    label: kids
```

```bash
kubectl apply -f sonarr-tag.yaml
```

### 5. Check the result

```bash
kubectl -n web get tags.config.sonarr.kbridge.io
```

```text
NAME   READY   SYNCED   EXTERNAL-NAME   AGE
kids   True    True     1               30s
```

`SYNCED` says that the last sync succeeded, and `READY` that the object exists. When one stays `False`, the reason is in the conditions, which [Status](operating.md#status) lists :

```bash
kubectl -n web describe tags.config.sonarr.kbridge.io kids
```

## A whole setup

[`examples/sonarr-setup/`](examples/sonarr-setup) sets up an empty Sonarr without its web interface : the folders, a quality profile of the TRaSH Guides with its custom formats, the download client, an indexer and the settings.

| File | Content |
|---|---|
| [`secrets.sh`](examples/sonarr-setup/secrets.sh) | The Secrets of the API key, of the GitHub token and of the key that the indexer sends to Prowlarr |
| [`providerconfig.yaml`](examples/sonarr-setup/providerconfig.yaml) | Where the API is |
| [`github.yaml`](examples/sonarr-setup/github.yaml) | Where the guides are read |
| [`library.yaml`](examples/sonarr-setup/library.yaml) | Two `RootFolder` |
| [`trash-profiles.yaml`](examples/sonarr-setup/trash-profiles.yaml) | A `SonarrTrashProfiles` that installs the WEB-1080p profile of the guides and the custom formats it scores |
| [`delay-profile.yaml`](examples/sonarr-setup/delay-profile.yaml) | The `DelayProfile` that Sonarr ships, taken over |
| [`integrations.yaml`](examples/sonarr-setup/integrations.yaml) | qBittorrent, and an indexer through Prowlarr |
| [`settings.yaml`](examples/sonarr-setup/settings.yaml) | Naming, media management and the handling of a finished download |

Sonarr must start with a key that is known before it runs : set `SONARR__AUTH__APIKEY` in its environment, and give the same value to `secrets.sh`.

The profile comes from the [`SonarrTrashProfiles` type](trash-guides.md), which needs [kro](composing-with-kro.md) and the `github` provider. Install the type once :

```bash
kubectl apply -f docs/examples/kro/rbac.yaml
kubectl apply -f docs/examples/kro/sonarr-trash-profiles-rgd.yaml
```

Then apply the example :

```bash
kubectl create namespace media
sh docs/examples/sonarr-setup/secrets.sh
kubectl apply -f docs/examples/sonarr-setup/providerconfig.yaml -f docs/examples/sonarr-setup/github.yaml
kubectl apply -f docs/examples/sonarr-setup/library.yaml -f docs/examples/sonarr-setup/trash-profiles.yaml \
  -f docs/examples/sonarr-setup/delay-profile.yaml -f docs/examples/sonarr-setup/integrations.yaml \
  -f docs/examples/sonarr-setup/settings.yaml
kubectl -n media get sonarrtrashprofiles,customformats.profile.sonarr.kbridge.io,qualityprofiles.profile.sonarr.kbridge.io
```

The files can be applied together, in any order. kro creates the custom formats first and the quality profile once Sonarr holds them, so the profile is never sent before its formats.

To install another profile of the guides, add its address to `templateUrls`. [TRaSH Guides profiles](trash-guides.md) lists the other parameters.

The five quality profiles that Sonarr ships stay beside the one of the example.

## A chart of the setup

[`examples/sonarr-chart`](examples/sonarr-chart/) is a Helm chart that installs every kbridge resource of a Sonarr as one release. `values.yaml` holds what differs from one instance to another, and the templates hold the rest :

| Template | Holds |
|---|---|
| [`providerconfig.yaml`](examples/sonarr-chart/templates/providerconfig.yaml) | The `ProviderConfig` of Sonarr, and one of GitHub for the guides. |
| [`settings.yaml`](examples/sonarr-chart/templates/settings.yaml) | The settings of Sonarr. |
| [`library.yaml`](examples/sonarr-chart/templates/library.yaml) | One `RootFolder` for each folder of `rootFolders`. |
| [`integrations.yaml`](examples/sonarr-chart/templates/integrations.yaml) | qBittorrent, and an indexer through Prowlarr. |
| [`delay-profile.yaml`](examples/sonarr-chart/templates/delay-profile.yaml) | The `DelayProfile` that Sonarr ships, taken over. |
| [`trash-profiles.yaml`](examples/sonarr-chart/templates/trash-profiles.yaml) | A `SonarrTrashProfiles` that installs the profiles of `trash.templateUrls`, with the custom formats they score. |
| [`dns.yaml`](examples/sonarr-chart/templates/dns.yaml) | An `IngressLocalDNS` that keeps a record of the UniFi gateway on the host of the Ingress of Sonarr. |

The last two are [kro](composing-with-kro.md) types. kbridge reads the [TRaSH Guides](trash-guides.md) from GitHub and kro turns them into custom formats and quality profiles, so a change of the guides reaches Sonarr without a new release. For the name, kro reads the Ingress and kbridge writes the [record](unifi-dns.md#following-an-ingress-with-kro), which follows a new host or a new address.

The chart needs kro in the cluster, and the `sonarr`, `github` and `unifi` providers in kbridge. Install the two types once :

```bash
kubectl apply -f docs/examples/kro/rbac.yaml
kubectl apply -f docs/examples/kro/sonarr-trash-profiles-rgd.yaml
kubectl apply -f docs/examples/kro/ingress-local-dns-rgd.yaml
```

The chart holds no secret. It names the Secrets that [`secrets.sh`](examples/sonarr-setup/secrets.sh) creates :

```bash
sh docs/examples/sonarr-setup/secrets.sh
helm template sonarr-config docs/examples/sonarr-chart --namespace media
helm upgrade --install sonarr-config docs/examples/sonarr-chart --namespace media --values my-values.yaml
kubectl -n media get sonarrtrashprofiles,ingresslocaldns,qualityprofiles.profile.sonarr.kbridge.io
```

`helm template` shows the manifests before anything is installed. `my-values.yaml` only needs the values to change, since the defaults of `values.yaml` apply to the rest.

The release namespace is the one that both `ProviderConfig` allow and the one of every resource, so install the chart where the Ingress of Sonarr is.

Set `dns.enabled` to `false` on a cluster without a UniFi gateway. The record uses the `unifi-home` `ProviderConfig`, which must allow the namespace of the release.

## Prerequisites

- A recent Sonarr with the API v3.
- The API key that Settings > General shows. It gives every right on the instance : Sonarr has no narrower key.
- HTTPS with a trusted certificate, or one of the choices of [Self-hosted APIs](operating.md#self-hosted-apis).
- A base URL, if the instance has one, before `/api/v3` in the endpoint.

## Kinds

Four API groups hold the kinds : `config`, `integration`, `profile` and `library`, each followed by `.sonarr.kbridge.io`.

| Kind | Descriptor | Object |
|---|---|---|
| `Tag` | [`tag.yaml`](../providers/sonarr/tag.yaml) | A tag, which the other kinds name by its label. |
| `RootFolder` | [`root-folder.yaml`](../providers/sonarr/root-folder.yaml) | A root folder. Its path cannot change. |
| `HostConfig`, `UIConfig`, `NamingConfig`, `MediaManagementConfig`, `IndexerConfig`, `DownloadClientConfig`, `ImportListConfig` | `*-config.yaml` | The settings pages of the application. See [Settings that exist once](#settings-that-exist-once). |
| `QualityDefinition` | [`quality-definition.yaml`](../providers/sonarr/quality-definition.yaml) | Title and sizes of one quality that the application defines. |
| `Indexer`, `DownloadClient`, `Notification`, `ImportList` | [`indexer.yaml`](../providers/sonarr/indexer.yaml) and the like | See [Integrations](#integrations). |
| `Metadata` | [`metadata.yaml`](../providers/sonarr/metadata.yaml) | One metadata consumer that the application defines, named by its `implementation`. |
| `RemotePathMapping` | [`remote-path-mapping.yaml`](../providers/sonarr/remote-path-mapping.yaml) | `host`, `remotePath` and `localPath`. Both paths end with their separator. |
| `ImportListExclusion` | [`import-list-exclusion.yaml`](../providers/sonarr/import-list-exclusion.yaml) | `tvdbId`, `title`. |
| `AutoTagging` | [`auto-tagging.yaml`](../providers/sonarr/auto-tagging.yaml) | A rule that sets tags, with its conditions. |
| `CustomFormat` | [`custom-format.yaml`](../providers/sonarr/custom-format.yaml) | A custom format, with its conditions. |
| `QualityProfile` | [`quality-profile.yaml`](../providers/sonarr/quality-profile.yaml) | See [Quality profiles](#quality-profiles). |
| `DelayProfile` | [`delay-profile.yaml`](../providers/sonarr/delay-profile.yaml) | Delays for each protocol, for the series that carry its tags. |
| `ReleaseProfile` | [`release-profile.yaml`](../providers/sonarr/release-profile.yaml) | `required` and `ignored` terms, `indexer`, `tags`, `excludedTags`, and the air date fields of recent versions. |
| `Series` | [`series.yaml`](../providers/sonarr/series.yaml) | A series of the library, named by its TheTVDB identifier. |

The schema of each kind is in its descriptor, and `kubectl explain` shows it once the CRDs are installed.

A field of the API keeps its name. The only exception is `enable`, which reads `enabled` as in the other providers.

## Names instead of identifiers

Sonarr links its objects by numbers. A spec never holds one : it gives the label of a tag, the name of a quality profile, of a download client or of an indexer, the path of a root folder. kbridge looks the number up at each sync, and an unknown name fails the sync with that name in the error.

Create the named object first. kbridge does not order the resources : a resource that names a missing object fails, then succeeds at a later sync. To order them, see [Composing with kro](composing-with-kro.md).

## Settings that exist once

`HostConfig`, `UIConfig`, `NamingConfig`, `MediaManagementConfig`, `IndexerConfig`, `DownloadClientConfig`, `ImportListConfig` and `QualityDefinition` describe settings that Sonarr always has. The first sync takes them over, and applies the fields of the spec. A field left out keeps its value. Deleting the resource leaves the settings as they are : the API has no call that resets them.

Keep one resource of each kind for each `ProviderConfig` : two would overwrite each other. `HostConfig` leaves out the address, the port and the API key of the instance, which a mistake would lock kbridge out of, and the user name and password of the web interface.

`authenticationMethod`, `authenticationRequired`, `allowedHosts` and `trustedNetworks` change who must sign in to the web interface. kbridge signs in with the API key, so a mistake there does not lock it out : correct the resource. The application refuses `forms` until a user exists, and `basic`, which it no longer supports. It also requires `allowedHosts` when `authenticationRequired` is not `enabled`. `allowedHosts` must hold the host name of the `ProviderConfig` endpoint, or kbridge loses access too.

`Metadata` follows the same rule for each consumer, and the default `DelayProfile` can be adopted with its identifier, `1`, but never deleted.

## Integrations

`Indexer`, `DownloadClient`, `Notification` and `ImportList` share one shape :

| Field | Required | Mutable | Description |
|---|---|---|---|
| `name` | yes | yes | Unique within the kind. |
| `implementation`, `configContract` | yes | no | Type of the integration, such as `Newznab` and `NewznabSettings`. The `schema` call of the kind lists them : `GET /api/v3/indexer/schema`. |
| `settings` | no | yes | Settings of the implementation, under the names of the same call : `baseUrl`, `categories`, and so on. |
| `<setting>SecretRef` | no | yes | Value of a setting that the API never returns, such as `apiKeySecretRef` for `apiKey`. |
| `tags` | no | yes | Labels of tags. |

- `settings` : a setting left out keeps its value. A setting that the implementation does not have fails the sync.
- `<setting>SecretRef` : see [Write-only values](descriptor-reference.md#write-only-values). Each kind lists the ones it takes in `secretRefs` of its descriptor.

Then come the fields of each kind :

- `Indexer` : `enableRss`, `enableAutomaticSearch`, `enableInteractiveSearch`, `priority`, and `downloadClient`, the name of a client or an empty text for any.
- `DownloadClient` : `enabled`, `priority`, `removeCompletedDownloads`, `removeFailedDownloads`.
- `Notification` : the events, `onGrab`, `onDownload`, `onUpgrade`, `onImportComplete`, `onRename`, `onSeriesAdd`, `onSeriesDelete`, `onEpisodeFileDelete`, `onEpisodeFileDeleteForUpgrade`, and those of the health checks and updates.
- `ImportList` : `rootFolder` and `qualityProfile`, both required, then `enableAutomaticAdd`, `searchForMissingEpisodes`, `shouldMonitor`, `monitorNewItems`, `seriesType`, `seasonFolder`.

Sonarr masks a secret setting when it returns it, so kbridge cannot compare it : a value changed in the interface stays until the Secret changes. A secret setting written in `settings` works, but shows in the spec.

**Sonarr tests an enabled integration before it saves it.** A create or an update fails while the indexer or the client does not answer, or refuses the key, and the error says so. kbridge tries again at the next sync.

## Quality profiles

```yaml
forProvider:
  name: HD-1080p
  upgradeAllowed: true
  cutoff: WEB 1080p
  qualities:
    - name: Bluray-1080p
    - name: WEB 1080p
      qualities: [WEBDL-1080p, WEBRip-1080p]
    - name: HDTV-1080p
  formatScores:
    x265: -100
```

- `qualities` lists the allowed qualities, the preferred one first, as the interface shows them. Every quality left out is refused. An entry with its own `qualities` is a group, whose name is free.
- `cutoff` names the entry at which upgrades stop.
- `formatScores` gives a score to custom formats, by name. A format left out scores 0. Without the field, the scores stay as they are.
- `minFormatScore`, `cutoffFormatScore` and `minUpgradeFormatScore` are those of the interface.

Sonarr refuses to delete a profile that a series or an import list uses.

## Series

A `Series` names its series by `tvdbId`, the TheTVDB identifier, and Sonarr reads the title and the rest from there. `rootFolder` and `qualityProfile` are required; `monitored`, `seasonFolder`, `seriesType`, `monitorNewItems` and `tags` are optional.

`tvdbId` and `rootFolder` cannot change. Sonarr places the folder of the series under the root folder at creation : moving it is done in the interface, and the resource then reports the difference.

`addOptions` holds what Sonarr does at creation : `monitor`, the episodes monitored at creation, and `searchForMissingEpisodes`. kbridge sends it once and never compares it.

**Deleting the resource removes the series from Sonarr and keeps its files.** With `allowDestroy: true` in the spec, the files are deleted too. Set `spec.deletionPolicy: Orphan` to release the resource and leave the series.

The status shows the title and the path under `atProvider`.

## Not managed

The monitoring of each season and episode, commands such as a search or a backup, the queue, the history, the blocklist, and the user name and password of the web interface.

## Identifiers

Sonarr assigns a number to every object, which kbridge stores in the `kbridge.io/external-name` annotation. To manage an existing object, set this annotation, name the fields to look it up with in [`kbridge.io/adopt`](operating.md#adopting-by-fields), such as `name` or `label`, or use [discovery](discovery.md), which every kind has.

A create interrupted before kbridge recorded the number stops with `CreatePending`, as described in [Interrupted creates](operating.md#interrupted-creates).

## Examples

These files are in [`docs/examples`](examples/).

### `sonarr-tag.yaml`

A tag.

```yaml
# The other kinds name this tag by its label.
apiVersion: config.sonarr.kbridge.io/v1alpha1
kind: Tag
metadata:
  name: kids
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    label: kids
```

### `sonarr-root-folder.yaml`

A root folder.

```yaml
# The folder exists already, and Sonarr can write to it. Deleting the resource leaves the files.
apiVersion: config.sonarr.kbridge.io/v1alpha1
kind: RootFolder
metadata:
  name: library
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    path: /data/tv
```

### `sonarr-naming-config.yaml`

The naming settings, taken over.

```yaml
# These settings exist once: the first sync takes them over, and the fields left out keep their value.
# Deleting the resource leaves them as they are.
apiVersion: config.sonarr.kbridge.io/v1alpha1
kind: NamingConfig
metadata:
  name: naming
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    renameEpisodes: true
    replaceIllegalCharacters: true
    standardEpisodeFormat: "{Series TitleYear} - S{season:00}E{episode:00} - {Episode CleanTitle} [{Quality Full}]"
    seriesFolderFormat: "{Series TitleYear}"
    seasonFolderFormat: "Season {season:00}"
```

### `sonarr-download-client.yaml`

SABnzbd, with its API key in a Secret.

```yaml
# The settings are those of the implementation, as /downloadclient/schema lists them.
# The API key comes from the key "apiKey" of the Secret sabnzbd, which must carry kbridge.io/allow-export: "true".
apiVersion: integration.sonarr.kbridge.io/v1alpha1
kind: DownloadClient
metadata:
  name: sabnzbd
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    name: SABnzbd
    implementation: Sabnzbd
    configContract: SabnzbdSettings
    settings:
      host: sabnzbd.example.internal
      port: 443
      useSsl: true
      tvCategory: series
    apiKeySecretRef:
      name: sabnzbd
      key: apiKey
```

### `sonarr-indexer.yaml`

A Newznab indexer tied to that client.

```yaml
# Sonarr tests an enabled indexer before it saves it, so the indexer must answer.
# The API key comes from the key "apiKey" of the Secret nzbgeek, which must carry kbridge.io/allow-export: "true".
apiVersion: integration.sonarr.kbridge.io/v1alpha1
kind: Indexer
metadata:
  name: nzbgeek
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    name: NZBgeek
    implementation: Newznab
    configContract: NewznabSettings
    priority: 25
    downloadClient: SABnzbd
    settings:
      baseUrl: https://api.nzbgeek.info
      apiPath: /api
      categories: [5030, 5040]
    apiKeySecretRef:
      name: nzbgeek
      key: apiKey
```

### `sonarr-notification.yaml`

A Discord webhook, with its address in a Secret.

```yaml
# The webhook address is a secret that the API returns in clear: the Secret keeps it out of the spec.
# It comes from the key "url" of the Secret discord, which must carry kbridge.io/allow-export: "true".
apiVersion: integration.sonarr.kbridge.io/v1alpha1
kind: Notification
metadata:
  name: discord
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    name: Discord
    implementation: Discord
    configContract: DiscordSettings
    onDownload: true
    onUpgrade: true
    onHealthIssue: true
    settings:
      username: Sonarr
    webHookUrlSecretRef:
      name: discord
      key: url
```

### `sonarr-custom-format.yaml`

A format that matches x265 releases.

```yaml
# A release matches when its title holds the expression. The quality profiles give the format a score by its name.
apiVersion: profile.sonarr.kbridge.io/v1alpha1
kind: CustomFormat
metadata:
  name: x265
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    name: x265
    specifications:
      - name: x265
        implementation: ReleaseTitleSpecification
        settings:
          value: '[xh][ ._-]?265|\bHEVC\b'
```

### `sonarr-quality-profile.yaml`

A 1080p profile that scores that format down.

```yaml
# The qualities go from the preferred one down, and every quality left out is refused.
# The two web sources form a group, at which upgrades stop.
apiVersion: profile.sonarr.kbridge.io/v1alpha1
kind: QualityProfile
metadata:
  name: hd-1080p
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    name: HD-1080p
    upgradeAllowed: true
    cutoff: WEB 1080p
    qualities:
      - name: Bluray-1080p
      - name: WEB 1080p
        qualities: [WEBDL-1080p, WEBRip-1080p]
      - name: HDTV-1080p
    formatScores:
      x265: -100
```

### `sonarr-series.yaml`

A series, with its episodes searched for at creation.

```yaml
# The identifier comes from TheTVDB, and Sonarr reads the title and the episodes from there.
# Deleting the resource removes the series from Sonarr and keeps its files.
apiVersion: library.sonarr.kbridge.io/v1alpha1
kind: Series
metadata:
  name: breaking-bad
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    tvdbId: 81189
    rootFolder: /data/tv
    qualityProfile: HD-1080p
    monitored: true
    seasonFolder: true
    tags: [kids]
    addOptions:
      monitor: all
      searchForMissingEpisodes: true
```

### `sonarr-auto-tagging.yaml`

Tags series of these genres with `anime`. The tag must exist.

```yaml
# Sonarr adds the tag anime to what has one of these genres. The tag must exist.
apiVersion: integration.sonarr.kbridge.io/v1alpha1
kind: AutoTagging
metadata:
  name: animation
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    name: Animation
    tags: ["anime"]
    specifications:
      - name: Genre
        implementation: GenreSpecification
        settings:
          value: ["Animation", "Anime"]
```

### `sonarr-delay-profile.yaml`

Series with the tag `anime` prefer torrents, and wait an hour before they take a Usenet release.

```yaml
# What carries the tag anime prefers torrents, and waits an hour before it takes a Usenet release.
apiVersion: profile.sonarr.kbridge.io/v1alpha1
kind: DelayProfile
metadata:
  name: anime-torrents
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    preferredProtocol: torrent
    usenetDelay: 60
    tags: ["anime"]
```

### `sonarr-download-client-config.yaml`

The settings that every download client shares.

```yaml
# The settings shared by every download client. They exist once: the resource takes them over.
apiVersion: config.sonarr.kbridge.io/v1alpha1
kind: DownloadClientConfig
metadata:
  name: download-clients
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    autoRedownloadFailedFromInteractiveSearch: false
    enableCompletedDownloadHandling: true
```

### `sonarr-host-config.yaml`

The general settings of Sonarr, which exist once.

```yaml
# The general settings of Sonarr. They exist once: the resource takes them over.
# The proxy password comes from the key "password" of the Secret proxy, which must carry kbridge.io/allow-export: "true".
apiVersion: config.sonarr.kbridge.io/v1alpha1
kind: HostConfig
metadata:
  name: host
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    instanceName: Sonarr Home
    authenticationRequired: disabledForLocalAddresses
    allowedHosts: sonarr.example.internal
    trustedNetworks: 10.42.0.0/16
    analyticsEnabled: false
    backupRetention: 28
    proxyEnabled: true
    proxyHostname: proxy.example.internal
    proxyPasswordSecretRef:
      name: proxy
      key: password
```

### `sonarr-import-list-config.yaml`

What Sonarr does with what leaves an import list.

```yaml
# What Sonarr does with what leaves an import list. The settings exist once: the resource takes them over.
apiVersion: config.sonarr.kbridge.io/v1alpha1
kind: ImportListConfig
metadata:
  name: import-lists
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    listSyncLevel: keepAndTag
    listSyncTag: orphan
```

### `sonarr-import-list-exclusion.yaml`

An import list never adds this title again.

```yaml
# An import list never adds this title again.
apiVersion: integration.sonarr.kbridge.io/v1alpha1
kind: ImportListExclusion
metadata:
  name: never-again
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    tvdbId: 81189
    title: Breaking Bad
```

### `sonarr-import-list.yaml`

Everything a second instance holds is added to this one.

```yaml
# Everything a second instance holds is added to this one.
# The API key comes from the key "apiKey" of the Secret other, which must carry kbridge.io/allow-export: "true".
apiVersion: integration.sonarr.kbridge.io/v1alpha1
kind: ImportList
metadata:
  name: other-instance
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    name: Sonarr 4K
    implementation: SonarrImport
    configContract: SonarrSettings
    rootFolder: /data/tv
    qualityProfile: HD-1080p
    settings:
      baseUrl: https://sonarr-4k.example.internal
    apiKeySecretRef:
      name: other
      key: apiKey
```

### `sonarr-indexer-config.yaml`

The settings that every indexer shares.

```yaml
# The settings shared by every indexer. They exist once: the resource takes them over.
apiVersion: config.sonarr.kbridge.io/v1alpha1
kind: IndexerConfig
metadata:
  name: indexers
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    retention: 3000
    rssSyncInterval: 30
    minimumAge: 0
```

### `sonarr-media-management-config.yaml`

Deleted files go to a recycle bin for two weeks, and subtitles follow their video. The settings exist once.

```yaml
# Deleted files go to a recycle bin for two weeks, and subtitles follow their video. The settings exist once.
apiVersion: config.sonarr.kbridge.io/v1alpha1
kind: MediaManagementConfig
metadata:
  name: media-management
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    recycleBin: /media/.recycle
    recycleBinCleanupDays: 14
    importExtraFiles: true
    extraFileExtensions: srt
```

### `sonarr-metadata.yaml`

Metadata files that Kodi reads, written without the images.

```yaml
# Sonarr writes the metadata files that Kodi reads, without the images. The consumer exists already: the resource takes it over.
apiVersion: integration.sonarr.kbridge.io/v1alpha1
kind: Metadata
metadata:
  name: kodi
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    implementation: XbmcMetadata
    enabled: true
    settings:
      seriesImages: false
```

### `sonarr-quality-definition.yaml`

Sizes of one quality, in megabytes per minute, where a maximum of 0 means no limit.

```yaml
# Sizes of one quality, in megabytes per minute. A maximum of 0 means no limit. The quality exists already: the resource takes it over.
apiVersion: profile.sonarr.kbridge.io/v1alpha1
kind: QualityDefinition
metadata:
  name: hdtv-1080p
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    quality: HDTV-1080p
    minSize: 5
    preferredSize: 30
    maxSize: 0
```

### `sonarr-release-profile.yaml`

What carries the tag anime never takes a release whose name holds one of these words.

```yaml
# What carries the tag anime never takes a release whose name holds one of these words.
apiVersion: profile.sonarr.kbridge.io/v1alpha1
kind: ReleaseProfile
metadata:
  name: no-x265
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    name: No x265
    ignored: ["x265", "HEVC"]
    tags: ["anime"]
```

### `sonarr-remote-path-mapping.yaml`

The download client sees its folder under another path than Sonarr. Both paths end with a slash.

```yaml
# The download client sees its folder under another path than Sonarr. Both paths end with a slash.
apiVersion: integration.sonarr.kbridge.io/v1alpha1
kind: RemotePathMapping
metadata:
  name: sabnzbd
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    host: sabnzbd.example.internal
    remotePath: /downloads/complete/
    localPath: /data/downloads/
```

### `sonarr-ui-config.yaml`

The week starts on Monday and the clock shows 24 hours.

```yaml
# The week starts on Monday and the clock shows 24 hours. The settings exist once: the resource takes them over.
apiVersion: config.sonarr.kbridge.io/v1alpha1
kind: UIConfig
metadata:
  name: ui
  namespace: web
spec:
  providerConfigRef: sonarr
  forProvider:
    firstDayOfWeek: 1
    timeFormat: "HH:mm"
    theme: auto
```

### With kro

- [`kro/series-request-rgd.yaml`](examples/kro/series-request-rgd.yaml): A `SeriesRequest` type : a tag, then the series that carries it.
