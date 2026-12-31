# TrueNAS datasets, shares and snapshots

The `truenas` provider manages the storage of a TrueNAS system : datasets, NFS and SMB shares, and periodic snapshot tasks.

The descriptors use the REST API of TrueNAS 25.04. **TrueNAS deprecates this API and plans to remove it** in favour of a WebSocket API that kbridge does not speak : the [deprecation notes](https://www.truenas.com/docs/scale/gettingstarted/deprecations) give the release. Check them before you upgrade TrueNAS.

They follow the API specification and the source code of 25.04. On a real system, discovery has listed the shares, and existing datasets were adopted. Creates, updates, deletes and snapshot tasks passed scripted test cases only.

## Setup

These five steps go from the chart to a first dataset. Paste each block after you replace the example values with yours.

### 1. Install the provider

The chart installs the CRDs and the controllers of the providers that `providers` lists. On a release that already runs, name every provider you use : the value replaces the list.

```bash
helm upgrade --install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.8.0 \
  --namespace kbridge --create-namespace --set 'providers={truenas}'
```

[Installing with Helm](helm.md) has the other values.

### 2. Store the credentials

The API key goes in a Secret of the controller namespace.

```bash
# The API key goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs TRUENAS_KEY
printf '%s' "$TRUENAS_KEY" | kubectl -n kbridge create secret generic truenas-api-key --from-file=token=/dev/stdin
unset TRUENAS_KEY
```

### 3. Create the ProviderConfig

The `ProviderConfig` names the Secret, and `allowedNamespaces` lists the namespaces whose resources may use it. Save this file, set its values, then apply it with `kubectl apply -f`:

```yaml
# The endpoint is the HTTPS address of TrueNAS followed by /api/v2.0.
# The API key comes from the Secret kbridge/truenas-api-key (key token).
apiVersion: kbridge.io/v1alpha1
kind: ProviderConfig
metadata:
  name: nas
spec:
  provider: truenas
  allowedNamespaces: [web]
  endpoint: https://nas.example.internal/api/v2.0
  credentials:
    source: Secret
    secretRef:
      name: truenas-api-key
```

### 4. Create a first dataset

The namespace must be one that the `ProviderConfig` allows.

```bash
kubectl create namespace web
```

Save this manifest as `truenas-dataset.yaml`, with your own values :

```yaml
# Without allowDestroy, kbridge refuses to destroy the dataset, and Orphan releases the resource without touching it.
apiVersion: storage.truenas.kbridge.io/v1alpha1
kind: Dataset
metadata:
  name: media
  namespace: web
spec:
  providerConfigRef: nas
  deletionPolicy: Orphan
  forProvider:
    name: tank/media
    shareType: NFS
    comments: Films and series
    compression: ZSTD
    recordSize: 1M
    quota: 1099511627776
```

```bash
kubectl apply -f truenas-dataset.yaml
```

### 5. Check the result

```bash
kubectl -n web get datasets.storage.truenas.kbridge.io
```

```text
NAME    READY   SYNCED   EXTERNAL-NAME   AGE
media   True    True     tank/media      30s
```

`SYNCED` says that the last sync succeeded, and `READY` that the object exists. When one stays `False`, the reason is in the conditions, which [Status](operating.md#status) lists :

```bash
kubectl -n web describe datasets.storage.truenas.kbridge.io media
```

## Prerequisites

- TrueNAS 25.04.
- An API key, created in the web interface for a user who may manage datasets and shares.
- HTTPS with a trusted certificate, or one of the choices of [Self-hosted APIs](operating.md#self-hosted-apis).
- HTTPS all the way to TrueNAS, which **revokes an API key that it receives over plain HTTP**. A reverse proxy or an Ingress that talks HTTP to TrueNAS causes this even when its own address is HTTPS. Make it use HTTPS to TrueNAS, or give the address of TrueNAS itself as `endpoint`.

## Deleting a dataset

Deleting a dataset destroys its files, and TrueNAS deletes the shares and the tasks that use it at the same time. kbridge therefore refuses the deletion unless the spec holds `allowDestroy: true`. The resource then stays with `Synced=False` until you either :

- set `spec.deletionPolicy: Orphan`, which releases the resource and leaves the dataset, or
- set `spec.forProvider.allowDestroy: true`, which destroys it.

Even then, TrueNAS refuses to destroy a dataset that has children.

## Dataset fields

`Dataset.storage.truenas.kbridge.io`

| Field | Required | Mutable | Description |
|---|---|---|---|
| `name` | yes | no | Full path, which starts with the pool : `tank/media`. It is the external name of the resource. |
| `shareType` | no | no | Use that TrueNAS prepares the permissions for : `GENERIC`, `NFS`, `SMB`, `MULTIPROTOCOL` or `APPS`. It is sent at creation, and never read back. |
| `comments` | no | yes | Free text. |
| `compression` | no | yes | Such as `LZ4`, `ZSTD` or `OFF`. |
| `recordSize` | no | yes | Such as `128K` or `1M`. |
| `sync` | no | yes | `STANDARD`, `ALWAYS` or `DISABLED`. |
| `atime`, `readOnly` | no | yes | `ON` or `OFF`, quoted. |
| `quota`, `refQuota` | no | yes | Limit in bytes with and without the children and snapshots; `0` for none, or at least 1 GiB. |
| `allowDestroy` | no | yes | See [Deleting a dataset](#deleting-a-dataset). |

- `name`: the parent must exist. The pool alone, `tank`, names its root dataset : kbridge manages the properties of an existing one, and never creates or destroys it.

`compression`, `recordSize`, `sync`, `atime` and `readOnly` also take `INHERIT`, which follows the parent.

Not managed : volumes, encryption, permissions and ACLs.

## NFS share fields

`NFSShare.sharing.truenas.kbridge.io`

| Field | Required | Description |
|---|---|---|
| `path` | yes | Exported directory, under `/mnt`. |
| `comment` | no | Free text. |
| `networks`, `hosts` | no | Networks in CIDR form and hosts that may mount the share. **Without either, everyone can.** |
| `readOnly` | no | Refuse writes. |
| `maprootUser`, `maprootGroup` | no | Account that `root` of a client acts as. |
| `mapallUser`, `mapallGroup` | no | Account that every user of a client acts as. Not with `maprootUser`. |
| `security` | no | `SYS`, `KRB5`, `KRB5I`, `KRB5P`. |
| `enabled` | no | `false` keeps the share without serving it. |

## SMB share fields

`SMBShare.sharing.truenas.kbridge.io`: `name` and `path`, required, then `comment`, `readOnly`, `browsable`, `accessBasedEnumeration` and `enabled`. The share takes the default purpose of TrueNAS.

## Snapshot task fields

`SnapshotTask.storage.truenas.kbridge.io`

| Field | Required | Description |
|---|---|---|
| `dataset` | yes | Dataset to take snapshots of. |
| `keep` | yes | Age at which TrueNAS deletes a snapshot : `value` and `unit` (`HOUR`, `DAY`, `WEEK`, `MONTH`, `YEAR`). |
| `schedule` | yes | Cron fields as text : `minute`, `hour`, `dom`, `month`, `dow`, and the `begin` and `end` hours. |
| `recursive`, `exclude` | no | Include the children, except those listed. |
| `namingSchema` | no | Name of the snapshots, with `%Y`, `%m`, `%d`, `%H` and `%M`. |
| `allowEmpty` | no | Take a snapshot when nothing changed. |
| `enabled` | no | Run the task. |

Deleting a task leaves the snapshots it took.

## Identifiers

TrueNAS assigns a number to a share and to a task, which kbridge stores in the `kbridge.io/external-name` annotation. To manage an existing one, set this annotation, name the fields to look it up with in [`kbridge.io/adopt`](operating.md#adopting-by-fields), such as `path`, or use [discovery](discovery.md).

A create interrupted before kbridge recorded the number stops with `CreatePending`, as described in [Interrupted creates](operating.md#interrupted-creates).

## Examples

These files are in [`docs/examples`](examples/), and the test suite validates each of them against the generated CRDs.

### `truenas-dataset.yaml`

A dataset with a quota, which deleting the resource leaves in place.

```yaml
# Without allowDestroy, kbridge refuses to destroy the dataset, and Orphan releases the resource without touching it.
apiVersion: storage.truenas.kbridge.io/v1alpha1
kind: Dataset
metadata:
  name: media
  namespace: web
spec:
  providerConfigRef: nas
  deletionPolicy: Orphan
  forProvider:
    name: tank/media
    shareType: NFS
    comments: Films and series
    compression: ZSTD
    recordSize: 1M
    quota: 1099511627776
```

### `truenas-nfs-share.yaml`

Its export to one network.

```yaml
# TrueNAS assigns the identifier of the share, which kbridge stores in the kbridge.io/external-name annotation.
apiVersion: sharing.truenas.kbridge.io/v1alpha1
kind: NFSShare
metadata:
  name: media
  namespace: web
spec:
  providerConfigRef: nas
  forProvider:
    path: /mnt/tank/media
    comment: Films and series
    networks: [192.168.10.0/24]
    maprootUser: root
```

### `truenas-smb-share.yaml`

A read-only SMB share.

```yaml
# TrueNAS assigns the identifier of the share, which kbridge stores in the kbridge.io/external-name annotation.
apiVersion: sharing.truenas.kbridge.io/v1alpha1
kind: SMBShare
metadata:
  name: media
  namespace: web
spec:
  providerConfigRef: nas
  forProvider:
    name: Media
    path: /mnt/tank/media
    readOnly: true
```

### `truenas-snapshot-task.yaml`

A snapshot every night, kept two weeks.

```yaml
# A snapshot every night at 3:00, kept for two weeks.
apiVersion: storage.truenas.kbridge.io/v1alpha1
kind: SnapshotTask
metadata:
  name: media-nightly
  namespace: web
spec:
  providerConfigRef: nas
  forProvider:
    dataset: tank/media
    recursive: true
    keep: {value: 2, unit: WEEK}
    schedule: {minute: "0", hour: "3"}
```

### With kro

- [`kro/nas-share-rgd.yaml`](examples/kro/nas-share-rgd.yaml): A `NASShare` type : a dataset, its NFS share and its snapshots.
