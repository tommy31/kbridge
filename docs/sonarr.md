# Sonarr

The `sonarr` provider manages a Sonarr instance: its settings, its indexers, download clients and other integrations, its profiles and custom formats, and the series of its library.

The descriptors use the API v3 of Sonarr, and follow its specification and its source code. **They have not run against a real instance yet**: they passed scripted test cases only. Preview a [discovery](discovery.md) and try a change on one resource before you rely on them.

The [`radarr` provider](radarr.md) has the same kinds under the same names, with the same fields wherever the two APIs agree.

## Setup

Create the Secret, then the `ProviderConfig` that names it.

```bash
# The API key goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs SONARR_KEY
printf '%s' "$SONARR_KEY" | kubectl -n kbridge create secret generic sonarr-api-key --from-file=value=/dev/stdin
unset SONARR_KEY
```

Apply this file with `kubectl apply -f` once its values are yours:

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

## Prerequisites

- A recent Sonarr with the API v3.
- The API key that Settings > General shows. It gives every right on the instance: Sonarr has no narrower key.
- HTTPS with a trusted certificate, or one of the choices of [Self-hosted APIs](operating.md#self-hosted-apis).
- A base URL, if the instance has one, before `/api/v3` in the endpoint.

## Kinds

Four API groups hold the kinds: `config`, `integration`, `profile` and `library`, each followed by `.sonarr.kbridge.io`.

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

Sonarr links its objects by numbers. A spec never holds one: it gives the label of a tag, the name of a quality profile, of a download client or of an indexer, the path of a root folder. kbridge looks the number up at each sync, and an unknown name fails the sync with that name in the error.

Create the named object first. kbridge does not order the resources: a resource that names a missing object fails, then succeeds at a later sync. To order them, see [Composing with kro](composing-with-kro.md).

## Settings that exist once

`HostConfig`, `UIConfig`, `NamingConfig`, `MediaManagementConfig`, `IndexerConfig`, `DownloadClientConfig`, `ImportListConfig` and `QualityDefinition` describe settings that Sonarr always has. The first sync takes them over, and applies the fields of the spec. A field left out keeps its value. Deleting the resource leaves the settings as they are: the API has no call that resets them.

Keep one resource of each kind for each `ProviderConfig`: two would overwrite each other. `HostConfig` leaves out the address, the port, the authentication and the API key of the instance, which a mistake would lock kbridge out of.

`Metadata` follows the same rule for each consumer, and the default `DelayProfile` can be adopted with its identifier, `1`, but never deleted.

## Integrations

`Indexer`, `DownloadClient`, `Notification` and `ImportList` share one shape:

| Field | Required | Mutable | Description |
|---|---|---|---|
| `name` | yes | yes | Unique within the kind. |
| `implementation`, `configContract` | yes | no | Type of the integration, such as `Newznab` and `NewznabSettings`. The `schema` call of the kind lists them: `GET /api/v3/indexer/schema`. |
| `settings` | no | yes | Settings of the implementation, under the names of the same call: `baseUrl`, `categories`, and so on. A setting left out keeps its value. A setting that the implementation does not have fails the sync. |
| `<setting>SecretRef` | no | yes | Value of a setting that the API never returns, such as `apiKeySecretRef` for `apiKey`. See [Write-only values](descriptor-reference.md#write-only-values). Each kind lists the ones it takes in `secretRefs` of its descriptor. |
| `tags` | no | yes | Labels of tags. |

Then come the fields of each kind:

- `Indexer`: `enableRss`, `enableAutomaticSearch`, `enableInteractiveSearch`, `priority`, and `downloadClient`, the name of a client or an empty text for any.
- `DownloadClient`: `enabled`, `priority`, `removeCompletedDownloads`, `removeFailedDownloads`.
- `Notification`: the events, `onGrab`, `onDownload`, `onUpgrade`, `onImportComplete`, `onRename`, `onSeriesAdd`, `onSeriesDelete`, `onEpisodeFileDelete`, `onEpisodeFileDeleteForUpgrade`, and those of the health checks and updates.
- `ImportList`: `rootFolder` and `qualityProfile`, both required, then `enableAutomaticAdd`, `searchForMissingEpisodes`, `shouldMonitor`, `monitorNewItems`, `seriesType`, `seasonFolder`.

Sonarr masks a secret setting when it returns it, so kbridge cannot compare it: a value changed in the interface stays until the Secret changes. A secret setting written in `settings` works, but shows in the spec.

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

`tvdbId` and `rootFolder` cannot change. Sonarr places the folder of the series under the root folder at creation: moving it is done in the interface, and the resource then reports the difference.

`addOptions` holds what Sonarr does at creation: `monitor`, the episodes monitored at creation, and `searchForMissingEpisodes`. kbridge sends it once and never compares it.

**Deleting the resource removes the series from Sonarr and keeps its files.** With `allowDestroy: true` in the spec, the files are deleted too. Set `spec.deletionPolicy: Orphan` to release the resource and leave the series.

The status shows the title and the path under `atProvider`.

## Not managed

The monitoring of each season and episode, commands such as a search or a backup, the queue, the history, the blocklist, and the authentication settings of the application.

## Identifiers

Sonarr assigns a number to every object, which kbridge stores in the `kbridge.io/external-name` annotation. To manage an existing object, set this annotation, name the fields to look it up with in [`kbridge.io/adopt`](operating.md#adopting-by-fields), such as `name` or `label`, or use [discovery](discovery.md), which every kind has.

A create interrupted before kbridge recorded the number stops with `CreatePending`, as described in [Interrupted creates](operating.md#interrupted-creates).

## Examples

| File | Use |
|---|---|
| [`sonarr-tag.yaml`](examples/sonarr-tag.yaml) | A tag. |
| [`sonarr-root-folder.yaml`](examples/sonarr-root-folder.yaml) | A root folder. |
| [`sonarr-naming-config.yaml`](examples/sonarr-naming-config.yaml) | The naming settings, taken over. |
| [`sonarr-download-client.yaml`](examples/sonarr-download-client.yaml) | SABnzbd, with its API key in a Secret. |
| [`sonarr-indexer.yaml`](examples/sonarr-indexer.yaml) | A Newznab indexer tied to that client. |
| [`sonarr-notification.yaml`](examples/sonarr-notification.yaml) | A Discord webhook, with its address in a Secret. |
| [`sonarr-custom-format.yaml`](examples/sonarr-custom-format.yaml) | A format that matches x265 releases. |
| [`sonarr-quality-profile.yaml`](examples/sonarr-quality-profile.yaml) | A 1080p profile that scores that format down. |
| [`kro/series-request-rgd.yaml`](examples/kro/series-request-rgd.yaml) | A `SeriesRequest` type: a tag, then the series that carries it. |
| [`sonarr-series.yaml`](examples/sonarr-series.yaml) | A series, with its episodes searched for at creation. |
