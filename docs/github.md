# GitHub

The `github` provider reads a folder of a GitHub repository into the cluster. It writes nothing to GitHub : its only kind, `Directory`, exists so that other resources, such as a [kro](composing-with-kro.md) graph, can use files that a repository publishes. The [TRaSH Guides profiles](trash-guides.md) are built on it.

## Setup

Create the Secret, then the `ProviderConfig` that names it.

```bash
# The token goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs GITHUB_TOKEN
printf '%s' "$GITHUB_TOKEN" | kubectl -n kbridge create secret generic github-token --from-file=token=/dev/stdin
unset GITHUB_TOKEN
```

Apply this file with `kubectl apply -f` once its values are yours :

```yaml
# The token comes from the Secret kbridge/github-token (key token).
apiVersion: kbridge.io/v1alpha1
kind: ProviderConfig
metadata:
  name: github
spec:
  provider: github
  allowedNamespaces: [web]
  credentials:
    source: Secret
    secretRef:
      name: github-token
```

## Prerequisites

- A GitHub token. The API that reads a whole folder in one call refuses anonymous requests, even on a public repository.
- For a public repository, a fine-grained token with no permission at all is enough. For a private one, give it read access to the contents of that repository only.

## Directory

| Field | Description |
|---|---|
| `owner` | User or organization that owns the repository. Cannot change. |
| `repo` | Name of the repository. Cannot change. |
| `ref` | Branch, tag or commit to read. A branch follows its new commits; a commit pins the content. |
| `path` | Folder, from the root of the repository, without a leading or trailing slash. Cannot change. |

```yaml
# The quality profiles of the TRaSH Guides for Radarr, read from the master branch every 30 minutes.
# status.atProvider.files then holds the text of each file under its name.
apiVersion: content.github.kbridge.io/v1alpha1
kind: Directory
metadata:
  name: trash-radarr-profiles
  namespace: web
spec:
  providerConfigRef: github
  forProvider:
    owner: TRaSH-Guides
    repo: Guides
    ref: master
    path: docs/json/radarr/quality-profiles
```

Once synced, `status.atProvider.files` maps the name of each file of the folder to its text :

```bash
kubectl -n web get directories.content.github.kbridge.io trash-radarr-profiles \
  -o jsonpath='{.status.atProvider.files.hd-bluray-web\.json}'
```

kbridge reads the folder again every 30 minutes, and at once when `ref` changes.

## Behaviour and limits

- Creating the resource checks that the folder exists; deleting it deletes nothing on GitHub, whatever its `deletionPolicy`.
- Subfolders are left out, and so are binary files and files that GitHub truncates.
- The whole content is stored in the status of the resource, and Kubernetes refuses an object above about 1.5 MB. The largest folder of the TRaSH Guides weighs 0.5 MB. Point `path` at the narrowest folder that holds what you need.
- Discovery has nothing to find : a `Directory` is always written by hand or by a graph.
- A missing folder fails the creation with `no folder <path> at <ref> in <owner>/<repo>`, and a wrong token with the message of GitHub.
