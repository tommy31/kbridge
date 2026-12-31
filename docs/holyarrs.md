# HolyArrs

The `holyarrs` provider manages the setup of a [HolyArrs](https://holyarrs.com) instance : its Library folders and its settings. It leaves the titles of the Library, the requests and the downloads to the application.

The descriptors use the API v1 of HolyArrs 1.4. HolyArrs is in beta : read its release notes before an upgrade.

## Setup

These five steps go from the chart to a first Library folder. Replace the example values with yours before you paste each block.

### 1. Install the provider

The chart installs the CRDs and the controllers of the providers that `providers` lists. On a release that already runs, name every provider you use : the value replaces the list.

```bash
helm upgrade --install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.8.0 \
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

## Prerequisites

- HolyArrs 1.4 with an owner account. A new installation has none : create it in the browser, or at start with `HOLYARRS_OWNER_NAME` and `HOLYARRS_OWNER_PASSWORD_FILE`.
- An API key of the owner or of an admin with the scopes `read` and `write`. Make it in **My account > API keys**, or give it at start with `HOLYARRS_API_KEY_FILE`. It starts with `hak_`.
- The host of the endpoint in `HOLYARRS_ALLOWED_HOSTS`, when it is not an IP address.
- HTTPS with a trusted certificate, or one of the choices of [Self-hosted APIs](operating.md#self-hosted-apis).
- A URL base, if the instance has one, before `/api/v1` in the endpoint.

HolyArrs removes the API keys of a person whose password changes. kbridge is then refused with `sign in first` until the Secret holds a new key.

## Kinds

Two API groups hold the kinds : `library` and `settings`, each followed by `.holyarrs.kbridge.io`.

| Kind | Descriptor | Object |
|---|---|---|
| `LibraryFolder` | [`library-folder.yaml`](../providers/holyarrs/library-folder.yaml) | A Library folder. See [Library folders](#library-folders). |
| `NamingSettings` | [`naming-settings.yaml`](../providers/holyarrs/naming-settings.yaml) | The naming of movies, shows and music. See [Settings that exist once](#settings-that-exist-once). |

The schema of each kind is in its descriptor, and `kubectl explain` shows it once the CRDs are installed.

A field of the API keeps its name, written in camel case : `file_pattern` is `filePattern`.

## Library folders

| Field | Required | Mutable | Description |
|---|---|---|---|
| `path` | yes | no | A folder that exists in the application. It is used once, and cannot sit inside or around another Library folder. |
| `kind` | yes | no | `movie`, `show` or `music`. |
| `label` | no | yes | Name shown in the application. |

The path names the folder. HolyArrs gives each folder a number, which a new installation assigns again : kbridge looks it up at each write, so a resource finds its folder after the application was reinstalled, and a folder that already exists is taken over instead of created twice.

Deleting the resource removes the folder from the settings and leaves its files. HolyArrs refuses it while the folder holds titles.

## Settings that exist once

`NamingSettings` describes settings that HolyArrs always has. The first sync takes them over, and applies the fields of the spec. A field left out keeps its value. Deleting the resource leaves the settings as they are : the API has no call that resets them.

Keep one resource of the kind for each `ProviderConfig` : two would overwrite each other.

```yaml
# These settings exist once: the first sync takes them over, and the fields left out keep their value.
# Deleting the resource leaves them as they are.
apiVersion: settings.holyarrs.kbridge.io/v1alpha1
kind: NamingSettings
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

The fields follow the three parts of **Settings > Naming** :

- Movies : `renameOnImport`, `filePattern`, `folderPattern`, `colon`, `illegal`, `groupByGenre`, `groupByLetter`, `letterKeepArticles`, `titleLanguage`, `adoptScanLimit`.
- Shows : `showRenameOnImport`, `showFolderPattern`, `showColon`, `showIllegal`, `showGroupByLetter`, `seasonFolders`, `seasonFolderPattern`, `specialsFolder`, `episodePattern`, `dailyPattern`, `animePattern`, `multiEpisodeStyle`, `airDateStyle`, `absoluteDigits`.
- Music : `musicRenameOnImport`, `artistFolderPattern`, `albumFolderPattern`, `trackPattern`, `multiDiscTrackPattern`, `discFolders`, `discFolderPattern`, `musicColon`, `musicIllegal`, `musicReadTags`, `musicAdoptScanLimit`.

`GET /api/v1/settings/naming` lists, under `words`, the words that a pattern can hold.

## API behaviour to expect

- The API reads Library folders as a list only, so each sync of a folder reads all of them.
- A `PUT` of the settings keeps the fields that it leaves out, and ignores a field that it does not know.
- An error is one sentence in plain words, which the condition of the resource repeats : `the folder does not exist`, or `colon must be smart, dash, space_dash, space_dash_space or remove`.
- The OpenAPI file of the instance, `/api/v1/openapi.json`, lists fewer naming settings than the API returns. The descriptor follows the API.
