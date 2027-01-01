# HolyArrs

The `holyarrs` provider manages the setup of a [HolyArrs](https://holyarrs.com) instance : its Library folders, its Downloaders, Indexers, media servers, subtitle sites and Alerts, its Quality Rules and its settings. It leaves the titles of the Library, the requests and the downloads to the application.

The descriptors use the API v1 of HolyArrs 1.4. HolyArrs is in beta : read its release notes before an upgrade.

## Setup

These five steps go from the chart to a first Library folder. Replace the example values with yours before you paste each block.

### 1. Install the provider

The chart installs the CRDs and the controllers of the providers that `providers` lists. On a release that already runs, name every provider you use : the value replaces the list.

```bash
helm upgrade --install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.10.0 \
  --namespace kbridge --create-namespace --set 'providers={holyarrs}'
```

[Installing with Helm](helm.md) has the other values.

### 2. Store the credentials

The API key goes in a Secret of the controller namespace.

```bash
# The API key goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs HOLYARRS_KEY
printf '%s' "$HOLYARRS_KEY" | kubectl -n kbridge create secret generic holyarrs-api-key --from-file=value=/dev/stdin
unset HOLYARRS_KEY
```

### 3. Create the ProviderConfig

The `ProviderConfig` names the Secret, and `allowedNamespaces` lists the namespaces whose resources may use it. Save this file, set its values, then apply it with `kubectl apply -f` :

```yaml
# The endpoint is the HTTPS address of HolyArrs followed by /api/v1.
# The API key comes from the Secret kbridge/holyarrs-api-key (key value).
apiVersion: kbridge.io/v1alpha1
kind: ProviderConfig
metadata:
  name: holyarrs
spec:
  provider: holyarrs
  allowedNamespaces: [web]
  endpoint: https://holyarrs.example.internal/api/v1
  credentials:
    source: Secret
    secretRef:
      name: holyarrs-api-key
```

### 4. Create a first Library folder

The namespace must be one that the `ProviderConfig` allows.

```bash
kubectl create namespace web
```

Save this manifest as `holyarrs-library-folder.yaml`, with your own values :

```yaml
# The path names the folder: it must exist in the application, and it cannot change.
# Deleting the resource removes the folder from the settings and leaves its files.
apiVersion: library.holyarrs.kbridge.io/v1alpha1
kind: LibraryFolder
metadata:
  name: movies
  namespace: web
spec:
  providerConfigRef: holyarrs
  forProvider:
    path: /media/movies
    kind: movie
    label: Movies
```

```bash
kubectl apply -f holyarrs-library-folder.yaml
```

### 5. Check the result

```bash
kubectl -n web get libraryfolders.library.holyarrs.kbridge.io
```

```text
NAME     READY   SYNCED   EXTERNAL-NAME   AGE
movies   True    True     /media/movies   30s
```

`SYNCED` says that the last sync succeeded, and `READY` that the object exists. When one stays `False`, the reason is in the conditions, which [Status](operating.md#status) lists :

```bash
kubectl -n web describe libraryfolders.library.holyarrs.kbridge.io movies
```

## A whole setup

[`examples/holyarrs-setup/`](examples/holyarrs-setup) holds the setup of a real instance, cut down to two of each object : an empty HolyArrs reaches it without its web interface.

| File | Content |
|---|---|
| [`secrets.sh`](examples/holyarrs-setup/secrets.sh) | The Secret of the API key, and the Secret of the keys that the resources send |
| [`providerconfig.yaml`](examples/holyarrs-setup/providerconfig.yaml) | Where the API is |
| [`quality-rules.yaml`](examples/holyarrs-setup/quality-rules.yaml) | Two `PickRuleSet` scored by a TRaSH Guides profile, one for movies and one for shows |
| [`library-folders.yaml`](examples/holyarrs-setup/library-folders.yaml) | Two `LibraryFolder`, each with its default Quality Rules |
| [`integrations.yaml`](examples/holyarrs-setup/integrations.yaml) | qBittorrent, an indexer through Prowlarr, and Plex with a path pair for each folder |
| [`settings.yaml`](examples/holyarrs-setup/settings.yaml) | Naming, the defaults of a new title, and what happens to a finished download |
| [`imports.yaml`](examples/holyarrs-setup/imports.yaml) | The titles of Radarr and of Sonarr, taken over once |

```bash
kubectl create namespace media
sh docs/examples/holyarrs-setup/secrets.sh
kubectl apply -f docs/examples/holyarrs-setup/providerconfig.yaml
kubectl apply -f docs/examples/holyarrs-setup/quality-rules.yaml -f docs/examples/holyarrs-setup/library-folders.yaml \
  -f docs/examples/holyarrs-setup/integrations.yaml -f docs/examples/holyarrs-setup/settings.yaml
kubectl -n media get pickrulesets,libraryfolders,downloaders,sources,mediaservers
```

The resources can be applied together : one whose dependency is missing fails, then recovers alone. Apply `imports.yaml` once the folders and the Quality Rules are `Ready`, since an import that ran before them is not made again.

## Prerequisites

- HolyArrs 1.4 with an owner account. A new installation has none : create it in the browser, or at start with `HOLYARRS_OWNER_NAME` and `HOLYARRS_OWNER_PASSWORD_FILE`.
- An API key of the owner or of an admin with the scopes `read` and `write`. Make it in **My account > API keys**, or give it at start with `HOLYARRS_API_KEY_FILE`. It starts with `hak_`.
- The host of the endpoint in `HOLYARRS_ALLOWED_HOSTS`, when it is not an IP address.
- HTTPS with a trusted certificate, or one of the choices of [Self-hosted APIs](operating.md#self-hosted-apis).
- A URL base, if the instance has one, before `/api/v1` in the endpoint.

HolyArrs removes the API keys of a person whose password changes. kbridge is then refused with `sign in first` until the Secret holds a new key.

## Kinds

Four API groups hold the kinds : `library`, `integration`, `profile` and `config`, each followed by `.holyarrs.kbridge.io`.

| Kind | Descriptor | Object |
|---|---|---|
| `LibraryFolder` | [`library-folder.yaml`](../providers/holyarrs/library-folder.yaml) | A Library folder. See [Library folders](#library-folders). |
| `Downloader` | [`downloader.yaml`](../providers/holyarrs/downloader.yaml) | A download application : qBittorrent, SABnzbd, Transmission, NZBGet, Deluge, rTorrent or aria2. |
| `Source` | [`source.yaml`](../providers/holyarrs/source.yaml) | An Indexer : a Torznab or Newznab address, a feed, or a site that HolyArrs reads itself. |
| `MediaServer` | [`media-server.yaml`](../providers/holyarrs/media-server.yaml) | Plex, Jellyfin, Emby or a Subsonic-style server, told of what HolyArrs imports, renames and deletes. |
| `SubtitleSite` | [`subtitle-site.yaml`](../providers/holyarrs/subtitle-site.yaml) | A site that HolyArrs asks for subtitles. |
| `Alert` | [`alert.yaml`](../providers/holyarrs/alert.yaml) | A message sent at chosen moments : Discord, email, webhook, Telegram, ntfy, Gotify or Pushover. |
| `PickRuleSet` | [`pick-rules.yaml`](../providers/holyarrs/pick-rules.yaml) | Quality Rules, which the API calls Pick rules. See [Quality Rules](#quality-rules). |
| `OwnTrait` | [`own-trait.yaml`](../providers/holyarrs/own-trait.yaml) | A trait of your own, which the Quality Rules give points to, demand or refuse. See [Other objects](#other-objects). |
| `OutsideList` | [`outside-list.yaml`](../providers/holyarrs/outside-list.yaml) | A list of TMDB, Trakt or MDBList whose titles HolyArrs adds, or asks for, by itself. |
| `Import` | [`import.yaml`](../providers/holyarrs/import.yaml) | The import of what Radarr or Sonarr holds, made once. See [Import from Radarr and Sonarr](#import-from-radarr-and-sonarr). |
| `FollowedGroup` | [`followed-group.yaml`](../providers/holyarrs/followed-group.yaml) | A release group whose new releases HolyArrs lists, and downloads at once when asked to. |
| `StorageGroup` | [`storage-group.yaml`](../providers/holyarrs/storage-group.yaml) | Library folders among which HolyArrs chooses where a new title goes. |
| `NamingConfig` and 29 other `*Config` kinds | `*-config.yaml` | The settings pages of the application. See [Settings that exist once](#settings-that-exist-once). |
| `Schedule` | [`schedule.yaml`](../providers/holyarrs/schedule.yaml) | One task that the application runs at an interval. See [Schedules](#schedules). |

The schema of each kind is in its descriptor, and `kubectl explain` shows it once the CRDs are installed.

A field of the API keeps its name, written in camel case : `file_pattern` is `filePattern`. The only exception is the `body` of a `PickRuleSet`, which keeps the names of the API.

## Names instead of identifiers

HolyArrs links its objects by numbers, and a new installation assigns them again from 1. A resource never holds one : the name identifies a Downloader, a Source, a media server, a subtitle site, an Alert and Quality Rules, and the path identifies a Library folder. kbridge looks the number up at each write. A field that points at another object holds that path or that name too : `defaultPickRules` of a Library folder, and the `*LibraryFolder` and `*PickRules` fields of the settings.

Four things follow :

- A resource finds its object after the application was reinstalled.
- An object that already exists under that name is never created twice : the resource gets `AlreadyExists` until it asks for the [adoption](operating.md#adoption), with the name as external name.
- `name` cannot change. A new name is a new object : delete the resource and create another.
- An object renamed in the application is absent for kbridge, which creates it again under the name of the spec.

## Integrations

`Downloader`, `Source`, `MediaServer`, `SubtitleSite` and `Alert` share one behaviour :

- **A field left out keeps its value.** HolyArrs resets some fields that a change leaves out, such as `enabled` of an Alert, so kbridge sends back the value that the application holds for each field that the spec lacks.
- **A credential comes from a Secret.** HolyArrs masks it when it returns it, so kbridge cannot compare it : a value changed in the application stays until the Secret changes. See [Write-only values](descriptor-reference.md#write-only-values).
- **`kind` cannot change**, where the kind has one.
- **HolyArrs does not test an object when it saves it.** A wrong address is saved, and the state of the object shows in the application.

| Kind | Credentials | Other fields |
|---|---|---|
| `Downloader` | `secretSecretRef` | `kind`, `url`, `username`, `category`, `priority`, `pathMap`, `allowLocalNetwork`, `tags` |
| `Source` | `apiKeySecretRef`, `proxyPasswordSecretRef` | `format`, `protocol`, `url`, `site`, `kinds`, `minSeeders`, `priority`, `allowLocalNetwork`, `tags`, `multiLanguages`, `noLanguageLanguages`, `proxy`, `proxyAllowLocalNetwork` |
| `MediaServer` | `tokenSecretRef` | `kind`, `url`, `username`, `enabled`, `onImport`, `onRename`, `onDelete`, `pathFrom`, `pathTo`, `extraPathMappings`, `allowLocalNetwork`, `webUrl`, `plainPassword` |
| `SubtitleSite` | `apiKeySecretRef`, `passwordSecretRef` | `kind`, `enabled`, `url`, `username`, `priority`, `machineMade`, `allowLocalNetwork` |
| `Alert` | `urlSecretRef`, `secretSecretRef`, `appTokenSecretRef`, `botTokenSecretRef`, `smtpPassSecretRef` | `kind`, `enabled`, `moments`, `allowLocalNetwork`, then the fields of each kind |

```yaml
# The password comes from the key password of the Secret qbittorrent, in the namespace of the resource.
# The Secret must carry the annotation kbridge.io/allow-export: "true".
apiVersion: integration.holyarrs.kbridge.io/v1alpha1
kind: Downloader
metadata:
  name: qbittorrent
  namespace: web
spec:
  providerConfigRef: holyarrs
  forProvider:
    name: qBittorrent
    kind: qbittorrent
    url: http://qbittorrent.example.internal:8080
    username: admin
    secretSecretRef:
      name: qbittorrent
      key: password
    category: holyarrs
    allowLocalNetwork: true
```

Not managed yet : the categories of a Downloader for each kind of title and what it does after seeding, the limits, the categories and the uses of a Source, its sign-in on a built-in site, and the limits of a subtitle site. They keep the value that the application holds.

A media server that sees the files under other paths takes one pair for each folder : `pathFrom` and `pathTo` for the first, `extraPathMappings` for the others. HolyArrs uses the longest folder that matches.

`username` of a media server and of a subtitle site is sent but never read back : HolyArrs does not return it.

## Quality Rules

A `PickRuleSet` holds `name`, `kinds` and `body`, the rules themselves under the names of the API.

- **The creation needs every part** : `steps`, `good_enough_at`, `traits`, `must_have`, `never`, `min_points`, `size_limits`, `protocol`, `language`, `order`, `upgrade_min_points` and `proper_policy`. Make the rules in the application, then copy `body` from `GET /api/v1/pick-rules/{id}`.
- **Afterwards a part left out keeps its value**, and a part given replaces the whole part : `steps` lists every quality.
- The Quality Rules that HolyArrs ships, such as `Standard` and `4K`, are left out of a discovery. A resource can still name one, and then manages it.

### TRaSH Guides scores

`trash` applies a [TRaSH Guides](https://trash-guides.info) profile to the rules : HolyArrs makes one trait for each scored entry of the profile and gives it the score as points.

```yaml
forProvider:
  name: "[French MULTi.VF] HD Remux (1080p)"
  kinds: [movie]
  trash:
    app: radarr
    profileId: 6b93fe45f357e9a94228e5d4658e9bb5
  # body holds the whole rules, as without a profile.
```

- `app` is `radarr` for movies and `sonarr` for shows. `profileId` is the `id` that `GET /api/v1/trash/profiles?app=<app>` lists.
- **HolyArrs owns what the profile sets** : the traits made from it, and `min_points`, `good_enough_points` and `upgrade_min_points` of `body`. kbridge does not compare them, so the values of the spec for these three are those of the creation only.
- The traits and the points that `body.traits` lists stay, next to those of the profile.
- **The profile is applied at the creation, and again after each change of the rules** or when the rules lose its traits. kbridge does not follow the guides : a new score there reaches the rules at the next change, or through **Sync again** in the application.
- `steps` and `good_enough_at` are not set by the profile : write them to match it.
- HolyArrs reads the profile from `github.com` when it is applied. An unknown `profileId` is refused with `no such TRaSH Guides profile`.
- Removing `trash` from the spec puts back the traits and the thresholds of `body`. The traits made from the profile stay in the application, without points in these rules.

## Other objects

`OwnTrait`, `OutsideList`, `FollowedGroup` and `StorageGroup` are identified by their name, as the integrations are, and the name cannot change.

| Kind | Fields |
|---|---|
| `OwnTrait` | `match`, `terms` |
| `OutsideList` | `kind`, `ref`, `enabled`, `libraryFolder`, `pickRules`, `keepUpToDate`, `searchOnAdd`, `makeRequests`, `releaseGate`, `syncEveryHours` |
| `FollowedGroup` | `autoDownload` |
| `StorageGroup` | `enabled`, `libraryFolders`, `strategy`, `priority`, `minFreeSpace` |

```yaml
# The name identifies the trait and cannot change: the Quality Rules name it own:<number>.
apiVersion: profile.holyarrs.kbridge.io/v1alpha1
kind: OwnTrait
metadata:
  name: french-dub
  namespace: web
spec:
  providerConfigRef: holyarrs
  forProvider:
    name: French dub
    match: name
    terms: [TRUEFRENCH, '/\bVFF\b/']
```

- **A reference holds a path or a name** : `libraryFolder` and `libraryFolders` hold paths of Library folders, and `pickRules` the name of Quality Rules.
- **An Outside list adds titles to the Library**, or requests with `makeRequests`. It is the one kind of this provider that does : turn it off with `enabled: false` to keep the list and stop it.
- **A storage group holds only folders that HolyArrs writes to** : it refuses a look-only folder. `StorageGroupConfig` turns the groups on.
- A Trakt list needs the client id of Trakt, and a private MDBList list its key : `MetadataConfig` holds both.

Not managed : the choices of seasons and of 4K of an Outside list, and the order of the storage groups, which their `priority` gives.

## Import from Radarr and Sonarr

An `Import` brings what an old app holds into HolyArrs, once : its titles with the folder they are in, the releases turned down and the never-add list. HolyArrs only reads the old app, and it never moves, renames or deletes a media file.

```yaml
forProvider:
  kind: radarr
  url: http://radarr.web.svc.cluster.local:7878
  allowLocalNetwork: true
  apiKeySecretRef: {name: old-apps, key: radarr-api-key}
  skip: [pick_rules, sources, downloaders, naming]
```

- **One resource for each old app**, named by `kind` and `url`. `kind` is `radarr` or `sonarr`.
- **kbridge reads the app, tests the import, then starts it** from the plan that the test answered, and waits for its end : up to ten minutes for the test and thirty for the import. A library of 350 titles took eleven minutes.
- **`skip` leaves groups out** : `folders`, `pick_rules`, `sources`, `titles`, `never_add`, `outside_lists`, `collections`, `downloaders`, `turned_down`, `naming`, `subtitles`, `people`, `wishlist` and `alerts`. Leave out those that other resources manage, so that the import does not make a second copy.
- **A title takes the Quality Rules named like its quality profile** in the old app, so create the `PickRuleSet` and the `LibraryFolder` first. `pathRules` says where a folder of the old app is in HolyArrs when the paths differ.
- **An import cannot change** : every field is immutable. A new resource imports again and adds only what is new.
- **Deleting the resource leaves what the import added.** Undoing an import is done in HolyArrs, under **Settings > Import from Old Apps**, and removes its titles from the library.
- The import exists once HolyArrs lists a finished one that holds a read of the app. An import undone there is made again at the next sync.
- HolyArrs keeps the API key only until the import ends. An import that needs a choice for a person is refused : HolyArrs lists it under **Needs a choice**.
- The import turns **Rename on import** off for the kind of the old app, even when `naming` is left out.

## Library folders

| Field | Required | Mutable | Description |
|---|---|---|---|
| `path` | yes | no | A folder that exists in the application. It is used once, and cannot sit inside or around another Library folder. |
| `kind` | yes | no | `movie`, `show` or `music`. |
| `label` | no | yes | Name shown in the application. |
| `defaultPickRules` | no | yes | Name of the Quality Rules that a title added to this folder gets. An empty name clears the choice. |
| `lookOnly` | no | yes | Whether HolyArrs only lists what the folder holds : it then never downloads into it, and never renames, moves or deletes a file of it. For a folder that another application manages. |

The path names the folder. HolyArrs gives each folder a number, which a new installation assigns again : kbridge looks it up at each write, so a resource finds its folder after the application was reinstalled. See [Names instead of identifiers](#names-instead-of-identifiers).

Deleting the resource removes the folder from the settings and leaves its files. HolyArrs refuses it while the folder holds titles.

## Settings that exist once

Each `*Config` kind describes one block of settings that HolyArrs always has, read and written at `/api/v1/settings/<block>` unless the table gives another address. The first sync takes the block over, and applies the fields of the spec. A field left out keeps its value. Deleting the resource leaves the settings as they are : the API has no call that resets them.

Keep one resource of each kind for each `ProviderConfig` : two would overwrite each other.

| Kind | Block | Descriptor | Settings |
|---|---|---|---|
| `NamingConfig` | `naming` | [`naming-config.yaml`](../providers/holyarrs/naming-config.yaml) | The naming of movies, shows and music. |
| `AlertConfig` | `alerts` | [`alert-config.yaml`](../providers/holyarrs/alert-config.yaml) | How the Alerts group their messages. |
| `DefaultTrackConfig` | `default-tracks` | [`default-track-config.yaml`](../providers/holyarrs/default-track-config.yaml) | The audio and subtitle tracks that a file plays by default. |
| `DownloaderConfig` | `downloaders` | [`downloader-config.yaml`](../providers/holyarrs/downloader-config.yaml) | What the application does with stalled, failed and finished downloads. |
| `FileConfig` | `files` | [`file-config.yaml`](../providers/holyarrs/file-config.yaml) | The holding folder, the free space and what a deleted file means. |
| `HealthConfig` | `health` | [`health-config.yaml`](../providers/holyarrs/health-config.yaml) | The health checks and the check for a new version. |
| `MusicConfig` | `music` | [`music-config.yaml`](../providers/holyarrs/music-config.yaml) | Which albums of an artist are followed, and where their details come from. |
| `PlexArtworkConfig` | `plex-artwork` | [`plex-artwork-config.yaml`](../providers/holyarrs/plex-artwork-config.yaml) | Which way the artwork goes between the application and Plex. |
| `PlexLabelConfig` | `plex-labels` | [`plex-label-config.yaml`](../providers/holyarrs/plex-label-config.yaml) | The label that Plex gets for the titles of the application. |
| `ReleaseGateConfig` | `release-gate` | [`release-gate-config.yaml`](../providers/holyarrs/release-gate-config.yaml) | From which moment of its release a movie is searched. |
| `SearchConfig` | `search` | [`search-config.yaml`](../providers/holyarrs/search-config.yaml) | The searches for missing and better releases, and what an import refuses. |
| `ShowConfig` | `shows` | [`show-config.yaml`](../providers/holyarrs/show-config.yaml) | Which seasons of a show are followed, and where its details come from. |
| `SideFileConfig` | `side-files` | [`side-file-config.yaml`](../providers/holyarrs/side-file-config.yaml) | The files kept next to a video, such as subtitles. |
| `SubtitleConfig` | `subtitles` | [`subtitle-config.yaml`](../providers/holyarrs/subtitle-config.yaml) | The languages, the searches and the timing of the subtitles. |
| `TrailerConfig` | `trailers` | [`trailer-config.yaml`](../providers/holyarrs/trailer-config.yaml) | The trailers of the Explore page. |
| `UIConfig` | `ui` | [`ui-config.yaml`](../providers/holyarrs/ui-config.yaml) | The interface, the artwork cache, the history and the log level. |
| `WatchHistoryConfig` | `watch-history` | [`watch-history-config.yaml`](../providers/holyarrs/watch-history-config.yaml) | Whether the application reads what was watched on the media servers. |
| `ThemeConfig` | `theme` | [`theme-config.yaml`](../providers/holyarrs/theme-config.yaml) | The theme that everyone gets unless they chose their own. |
| `IPCheckConfig` | `ip-check` | [`ip-check-config.yaml`](../providers/holyarrs/ip-check-config.yaml) | Whether the Status page shows the public address of the application and of its Downloaders. |
| `AskConfig` | `asks` | [`ask-config.yaml`](../providers/holyarrs/ask-config.yaml) | What a person may ask for, where an approved title goes and which lists add titles by themselves. |
| `TitleDefaultConfig` | `title-defaults` | [`title-default-config.yaml`](../providers/holyarrs/title-default-config.yaml) | The Library folder, the Quality Rules and the searches that a new movie or show gets. |
| `ImportFolderConfig` | `import-folders` | [`import-folder-config.yaml`](../providers/holyarrs/import-folder-config.yaml) | The folders that an import may read besides the Library folders and those of the Downloaders. |
| `MetadataConfig` | `metadata` | [`metadata-config.yaml`](../providers/holyarrs/metadata-config.yaml) | Where the details of the titles come from, and the keys of the outside services. See [Settings that hold credentials](#settings-that-hold-credentials). |
| `ProxyConfig` | `proxy` | [`proxy-config.yaml`](../providers/holyarrs/proxy-config.yaml) | The proxy that the application uses for its own calls. |
| `SubtitleTranslatorConfig` | `subtitles/translator` | [`subtitle-translator-config.yaml`](../providers/holyarrs/subtitle-translator-config.yaml) | The service that translates a subtitle when no site has one in the wanted language. |
| `WeTrakrConfig` | `wetrakr` | [`wetrakr-config.yaml`](../providers/holyarrs/wetrakr-config.yaml) | The WeTrakr application that people link their account with. |
| `OldAppAPIConfig` | `old-app-api` | [`old-app-api-config.yaml`](../providers/holyarrs/old-app-api-config.yaml) | Whether the application answers the API of Sonarr, Radarr and Lidarr, for the tools that only speak it. |
| `SignInConfig` | `settings` | [`sign-in-config.yaml`](../providers/holyarrs/sign-in-config.yaml) | The shortest password, the second factor of the admins and who may sign in with a media server. Read at `/api/v1/auth/settings`. |
| `StorageGroupConfig` | `storage-groups` | [`storage-group-config.yaml`](../providers/holyarrs/storage-group-config.yaml) | Whether the storage groups choose where a new title goes. Read at `/api/v1/storage-groups`. |
| `BackupConfig` | `backups` | [`backup-config.yaml`](../providers/holyarrs/backup-config.yaml) | How often the application backs itself up and how many backups it keeps. Read at `/api/v1/backups`. |

A field is the one of the API with its name in camel case, and `kubectl explain` lists them. `GET /api/v1/settings/<block>` shows the values of an instance.

```yaml
# These settings exist once: the first sync takes them over, and the fields left out keep their value.
# Deleting the resource leaves them as they are.
apiVersion: config.holyarrs.kbridge.io/v1alpha1
kind: SearchConfig
metadata:
  name: search
  namespace: web
spec:
  providerConfigRef: holyarrs
  forProvider:
    feedCheckMinutes: 15
    missingSearchShows: true
    seasonPackPrefer: rank
    refuseEarlyReleases: true
    minimumAgeMinutes: 30
```

HolyArrs refuses some settings without the others : a release gate without its delay, the side files without their types. kbridge therefore sends the whole block at each write, with the values that the application holds for the fields that the spec lacks.

Some fields of a block are left out, because the API ignores a change of them or because they hold a structure of their own :

- `DownloaderConfig` : `fail_dangerous`, `remove_delete_files`, `remove_turn_down`, `remove_search_again`, `downloads_sync`.
- `HealthConfig` : `update_check_default`.
- `SubtitleConfig` : `show_languages`, `clean`.
- `AskConfig` : `qualities`, `streaming_services`.
- `ImportFolderConfig` : every list but `extra_folders`, which is the only one that the API takes.
- `IPCheckConfig` : the addresses, which the application finds by itself.
- `OldAppAPIConfig` : the keys of that API, which HolyArrs makes only for a person who just gave a password.
- `SignInConfig` : the settings that open the application without a password or that can lock everyone out, which are the local network, the trusted proxies and the allowed hosts.

### Settings that name folders and rules

`AskConfig` and `TitleDefaultConfig` point at Library folders and at Quality Rules. A field that ends in `LibraryFolder` holds the path of a Library folder, and one that ends in `PickRules` the name of Quality Rules : `library_folder_id` of the API is `libraryFolder`. An empty value leaves the choice to the application, which then takes the first Library folder of the kind and the Quality Rules of that folder.

```yaml
# A Library folder is named by its path and Pick rules by their name: kbridge sends their numbers.
# These settings exist once: the first sync takes them over, and the fields left out keep their value.
apiVersion: config.holyarrs.kbridge.io/v1alpha1
kind: TitleDefaultConfig
metadata:
  name: title-defaults
  namespace: web
spec:
  providerConfigRef: holyarrs
  forProvider:
    movie:
      libraryFolder: /media/movies
      pickRules: Standard
      searchOnAdd: true
    show:
      libraryFolder: /media/shows
      keepUpToDate: true
```

- The folder and the rules must exist before the sync : create the `LibraryFolder` and the `PickRuleSet` in the same commit, and the resource succeeds once they are there.
- HolyArrs refuses a folder of the wrong kind with `that Library folder is gone or is not for this kind`.
- `movie` and `show` of a `TitleDefaultConfig` are compared field by field : a field that the spec leaves out keeps its value.

### Naming

```yaml
# These settings exist once: the first sync takes them over, and the fields left out keep their value.
# Deleting the resource leaves them as they are.
apiVersion: config.holyarrs.kbridge.io/v1alpha1
kind: NamingConfig
metadata:
  name: naming
  namespace: web
spec:
  providerConfigRef: holyarrs
  forProvider:
    renameOnImport: true
    filePattern: "{title} ({year}) {quality}"
    folderPattern: "{title} ({year})"
    seasonFolders: true
    episodePattern: "{title} - {episode} - {episode_title} {quality}"
```

The fields of `NamingConfig` follow the three parts of **Settings > Naming** :

- Movies : `renameOnImport`, `filePattern`, `folderPattern`, `colon`, `illegal`, `groupByGenre`, `groupByLetter`, `letterKeepArticles`, `titleLanguage`, `adoptScanLimit`.
- Shows : `showRenameOnImport`, `showFolderPattern`, `showColon`, `showIllegal`, `showGroupByLetter`, `seasonFolders`, `seasonFolderPattern`, `specialsFolder`, `episodePattern`, `dailyPattern`, `animePattern`, `multiEpisodeStyle`, `airDateStyle`, `absoluteDigits`.
- Music : `musicRenameOnImport`, `artistFolderPattern`, `albumFolderPattern`, `trackPattern`, `multiDiscTrackPattern`, `discFolders`, `discFolderPattern`, `musicColon`, `musicIllegal`, `musicReadTags`, `musicAdoptScanLimit`.

`GET /api/v1/settings/naming` lists, under `words`, the words that a pattern can hold.

### Settings that hold credentials

`MetadataConfig`, `ProxyConfig`, `SubtitleTranslatorConfig` and `WeTrakrConfig` take their credentials from Secrets, as the [integrations](#integrations) do. HolyArrs tells at most whether a credential is set, so a value changed in the application stays until the Secret changes.

| Kind | Credentials | Other fields |
|---|---|---|
| `MetadataConfig` | `tmdbTokenSecretRef`, `tvdbKeySecretRef`, `tvdbPinSecretRef`, `mdblistKeySecretRef`, `fanartKeySecretRef`, `omdbKeySecretRef`, `traktKeySecretRef`, `traktSecretSecretRef`, `traktTokenSecretRef`, `simklKeySecretRef` | `mode`, `extras` |
| `ProxyConfig` | `passwordSecretRef` | `type`, `host`, `port`, `username`, `bypass`, `bypassLocal` |
| `SubtitleTranslatorConfig` | `keySecretRef` | `kind`, `url`, `model`, `builtInAuto` |
| `WeTrakrConfig` | `clientSecretSecretRef` | `clientId` |

```yaml
# Each key comes from the Secret metadata-keys, in the namespace of the resource.
# The Secret must carry the annotation kbridge.io/allow-export: "true".
apiVersion: config.holyarrs.kbridge.io/v1alpha1
kind: MetadataConfig
metadata:
  name: metadata
  namespace: web
spec:
  providerConfigRef: holyarrs
  forProvider:
    mode: own
    extras: [streaming]
    tmdbTokenSecretRef:
      name: metadata-keys
      key: tmdb-token
    traktKeySecretRef:
      name: metadata-keys
      key: trakt-client-id
```

- **`MetadataConfig` holds the keys of Trakt and Simkl too**, which the Outside lists, the reviews and the watch history use. The MDBList key is the one of the Outside lists.
- **HolyArrs cannot forget the client id of Trakt nor the Trakt VIP token.** The API has no call that removes them : a new value replaces them, and a reference taken off the resource leaves the value in the application.
- **A wrong proxy cuts the calls of the application** to the details of the titles, the Indexers and the media servers, until it is corrected. HolyArrs wants the password itself with a new type, host or port : reference its Secret.
- **HolyArrs refuses a `mode` that its Docker settings fix**, with `Set by your Docker settings`.

### Settings not managed

The parts of the application (movies, shows, music, subtitles, requests, sources) are turned on and off by a call that asks for a confirmation, and have no kind. The single sign-on, the URL base and the hands-off switch have none either : the API refuses an API key for the first, and the other two change how kbridge reaches the application.

## Schedules

A `Schedule` is one task that HolyArrs runs at an interval, named by its `kind` : `refresh_titles`, `feed_check`, `search_missing` and the others that `GET /api/v1/schedules` lists.

| Field | Required | Mutable | Description |
|---|---|---|---|
| `kind` | yes | no | Name of the task. |
| `everySeconds` | no | yes | Interval. Each task has its own bounds and step, which the list gives as `min_s`, `max_s` and `step_s`. |
| `enabled` | no | yes | Only `refresh_titles` and `rescan_library` can be turned off. |

```yaml
# The application defines its tasks: the resource takes this one over, and deleting it leaves the task as it is.
apiVersion: config.holyarrs.kbridge.io/v1alpha1
kind: Schedule
metadata:
  name: search-missing
  namespace: web
spec:
  providerConfigRef: holyarrs
  forProvider:
    kind: search_missing
    everySeconds: 43200
```

The application defines its tasks : a resource takes one over, never creates one, and deleting it leaves the task as it is. HolyArrs refuses the switch of a task that cannot be turned off, so kbridge sends `enabled` only when it differs.

## API behaviour to expect

- The API reads the objects of a kind as a list only, so each sync of an object reads all of them. Only Quality Rules have a call that reads one.
- The numbers are assigned again : a Downloader deleted and created again can get the number of the one before.
- A change that leaves out `enabled` turns an Alert on, and one that leaves out `name` gives a subtitle site the name of its kind.
- A `PUT` of the settings ignores a field that it does not know. The naming keeps the fields that a `PUT` leaves out, but other blocks refuse a field without the rest of the block.
- An error is one sentence in plain words, which the condition of the resource repeats : `the folder does not exist`, or `colon must be smart, dash, space_dash, space_dash_space or remove`.
- The OpenAPI file of the instance, `/api/v1/openapi.json`, lists fewer naming settings than the API returns. The descriptor follows the API.
