# Cloudflare R2 buckets

The `cloudflare/r2-bucket` descriptor manages R2 buckets as `Bucket.r2.cloudflare.kbridge.io` resources. It has run against the real Cloudflare API : this page describes that setup and the behaviour of the API that kbridge relies on.

## Setup

These five steps go from the chart to a first bucket. Paste each block after you replace the example values with yours.

### 1. Install the provider

The chart installs the CRDs and the controllers of the providers that `providers` lists. On a release that already runs, name every provider you use : the value replaces the list.

```bash
helm upgrade --install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.8.0 \
  --namespace kbridge --create-namespace --set 'providers={cloudflare/r2-bucket}'
```

[Installing with Helm](helm.md) has the other values.

### 2. Store the credentials

The API token goes in a Secret of the controller namespace.

```bash
# The token goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs CF_TOKEN
printf '%s' "$CF_TOKEN" | kubectl -n kbridge create secret generic cloudflare-token --from-file=token=/dev/stdin
unset CF_TOKEN
```

### 3. Create the ProviderConfig

`allowedNamespaces` lists the namespaces whose resources may use the token, and `values.accountId` is your account ID, which is not a secret. Save this file, set its values, then apply it with `kubectl apply -f`:

```yaml
# The API token comes from the Secret kbridge/cloudflare-token (key token); descriptors read the account from values.accountId.
apiVersion: kbridge.io/v1alpha1
kind: ProviderConfig
metadata:
  name: cloudflare-prod
spec:
  provider: cloudflare
  allowedNamespaces: [web]
  credentials:
    source: Secret
    secretRef:
      name: cloudflare-token
  values:
    accountId: REPLACE_WITH_ACCOUNT_ID
```

### 4. Create a first bucket

The namespace must be one that the `ProviderConfig` allows.

```bash
kubectl create namespace web
```

Save this manifest as `r2-bucket-minimal.yaml`, with your own values :

```yaml
# This smallest R2 bucket takes every default: drift is reverted (Reapply) and the bucket is deleted with the resource (Delete).
apiVersion: r2.cloudflare.kbridge.io/v1alpha1
kind: Bucket
metadata:
  name: uploads
  namespace: web
spec:
  providerConfigRef: cloudflare-prod
  forProvider:
    name: acme-web-uploads
```

```bash
kubectl apply -f r2-bucket-minimal.yaml
```

### 5. Check the result

```bash
kubectl -n web get buckets.r2.cloudflare.kbridge.io
```

```text
NAME      READY   SYNCED   EXTERNAL-NAME      AGE
uploads   True    True     acme-web-uploads   30s
```

`SYNCED` says that the last sync succeeded, and `READY` that the object exists. When one stays `False`, the reason is in the conditions, which [Status](operating.md#status) lists :

```bash
kubectl -n web describe buckets.r2.cloudflare.kbridge.io uploads
```

## Prerequisites

- R2 enabled on the Cloudflare account, in the dashboard under R2 Object Storage. Cloudflare asks for a payment method, even within the free tier.
- The account ID : run `npx wrangler whoami`, or copy it from the R2 Object Storage page of the dashboard.
- A dedicated API token, created under My Profile > API Tokens > Create Custom Token, with the single permission *Account > Workers R2 Storage > Edit*, limited to the account.

## Bucket fields

| Field | Required | Mutable | Description |
|---|---|---|---|
| `name` | yes | no | Bucket name : 3 to 63 lowercase letters, digits and hyphens, unique in the account. |
| `jurisdiction` | no | no | `default`, `eu`, `us`, `fedramp` or `fedramp-high`. |
| `locationHint` | no | no | `apac`, `eeur`, `enam`, `weur`, `wnam` or `oc`. Never compared. |
| `storageClass` | no | yes | `Standard` or `InfrequentAccess`: the default class of new objects. |

- `jurisdiction`: a bucket in a jurisdiction is only reachable through it, so kbridge sends the `cf-r2-jurisdiction` header on every request.
- `locationHint`: Cloudflare treats it as a preference, and a bucket asked for `weur` can land in `eeur`. kbridge therefore never compares it, and it never causes drift.
- `storageClass`: changing it leaves existing objects in their class. Infrequent Access costs less to store but bills reads and has a minimum storage duration : see Cloudflare's R2 pricing.

`status.atProvider` holds `jurisdiction` and `storageClass` as Cloudflare reports them.

## Examples

These files are in [`docs/examples`](examples/), and the test suite validates each of them against the generated CRDs.

### `r2-bucket-minimal.yaml`

A bucket with every default : drift reverted, bucket deleted with the resource.

```yaml
# This smallest R2 bucket takes every default: drift is reverted (Reapply) and the bucket is deleted with the resource (Delete).
apiVersion: r2.cloudflare.kbridge.io/v1alpha1
kind: Bucket
metadata:
  name: uploads
  namespace: web
spec:
  providerConfigRef: cloudflare-prod
  forProvider:
    name: acme-web-uploads
```

### `r2-bucket-archive.yaml`

An EU archive bucket in Infrequent Access, kept when the resource is deleted.

```yaml
# This EU archive bucket defaults to Infrequent Access, reverts a storage class changed in the dashboard and outlives the resource.
apiVersion: r2.cloudflare.kbridge.io/v1alpha1
kind: Bucket
metadata:
  name: archive
  namespace: web
spec:
  providerConfigRef: cloudflare-prod
  deletionPolicy: Orphan
  forProvider:
    name: acme-web-archive
    jurisdiction: eu
    locationHint: weur
    storageClass: InfrequentAccess
```

### `r2-bucket.yaml`

An EU bucket whose drift is reported and left alone (`Alert`).

```yaml
# This bucket reports drift without reverting it, and outlives the resource.
apiVersion: r2.cloudflare.kbridge.io/v1alpha1
kind: Bucket
metadata:
  name: static
  namespace: web
spec:
  providerConfigRef: cloudflare-prod
  driftPolicy: Alert
  deletionPolicy: Orphan
  forProvider:
    name: acme-web-static
    jurisdiction: eu
    locationHint: weur
    storageClass: Standard
```

### `r2-bucket-adopt.yaml`

A bucket created outside kbridge and taken over with the `kbridge.io/external-name` annotation.

```yaml
# The external-name annotation adopts a bucket created outside kbridge, and Orphan keeps it if the resource goes away.
apiVersion: r2.cloudflare.kbridge.io/v1alpha1
kind: Bucket
metadata:
  name: legacy-assets
  namespace: web
  annotations:
    kbridge.io/external-name: acme-legacy-assets
spec:
  providerConfigRef: cloudflare-prod
  deletionPolicy: Orphan
  forProvider:
    name: acme-legacy-assets
```

The examples use the namespace `web` and the `ProviderConfig` `cloudflare-prod`. Rename the buckets : names are unique per account.

```bash
kubectl apply -f docs/examples/r2-bucket-minimal.yaml
kubectl -n web get buckets.r2.cloudflare.kbridge.io
```

The adoption example needs the bucket to exist first. Otherwise the resource keeps reporting `ReconcileError` with "not found; it may not be visible yet" : remove the annotation to let kbridge create the bucket instead.

## Checking a bucket on the Cloudflare side

Wrangler shows what kbridge reads. Add `-J eu` for a bucket in the EU jurisdiction :

```bash
npx wrangler r2 bucket info acme-web-archive -J eu
```

To try drift handling, change the storage class outside kbridge, then trigger a sync by changing any annotation of the resource :

```bash
npx wrangler r2 bucket update storage-class acme-web-archive -s Standard -J eu
kubectl -n web annotate buckets.r2.cloudflare.kbridge.io archive example/sync="$(date +%s)" --overwrite
```

The resource gets a `DriftDetected` event, "changed outside kbridge : storageClass; drift policy Reapply", and the storage class goes back to `InfrequentAccess`.

## API behaviour to expect

| Situation | Cloudflare answer | What kbridge does |
|---|---|---|
| Invalid or malformed token | HTTP 400, error 9106 "Authentication failed" | `Synced=False` with `APIError` and the Cloudflare message. No retry before the next sync. |
| Recreating a bucket less than a minute after its deletion | HTTP 409, error 10073 "same-name recreation is blocked" | `Ready=False` with `ExternallyDeleted`, `Synced=False` with `APIError`. The next sync creates the bucket. |
| Deleting a bucket that still holds objects | HTTP 409, error 10008 "The bucket you tried to delete is not empty" | The resource stays in deletion with `APIError`. Empty the bucket, or set `deletionPolicy: Orphan` to release the resource and keep the bucket. |
| A bucket with the same name already exists | Found by the first read | `Synced=False` with `AlreadyExists`, no create. Set the `kbridge.io/external-name` annotation to adopt it. |
