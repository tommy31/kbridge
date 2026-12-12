# Cloudflare R2 buckets

The `cloudflare/r2-bucket` descriptor manages R2 buckets as `Bucket.r2.cloudflare.kbridge.io` resources. It has run against the real Cloudflare API: this page describes that setup and the behaviour of the API that kbridge relies on.

## Setup

Create the Secret, then the `ProviderConfig` that names it. `allowedNamespaces` lists the namespaces whose resources may use the token, and `values.accountId` is your account ID, which is not a secret.

```bash
# The token goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs CF_TOKEN
printf '%s' "$CF_TOKEN" | kubectl -n kbridge create secret generic cloudflare-token --from-file=token=/dev/stdin
unset CF_TOKEN
```

Apply this file with `kubectl apply -f` once its values are yours:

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


## Prerequisites

- R2 enabled on the Cloudflare account, in the dashboard under R2 Object Storage. Cloudflare asks for a payment method, even within the free tier.
- The account ID: run `npx wrangler whoami`, or copy it from the R2 Object Storage page of the dashboard.
- A dedicated API token, created under My Profile > API Tokens > Create Custom Token, with the single permission *Account > Workers R2 Storage > Edit*, limited to the account.

## Bucket fields

| Field | Required | Mutable | Description |
|---|---|---|---|
| `name` | yes | no | Bucket name: 3 to 63 lowercase letters, digits and hyphens, unique in the account. |
| `jurisdiction` | no | no | `default`, `eu`, `us`, `fedramp` or `fedramp-high`. A bucket in a jurisdiction is only reachable through it, so kbridge sends the `cf-r2-jurisdiction` header on every request. |
| `locationHint` | no | no | `apac`, `eeur`, `enam`, `weur`, `wnam` or `oc`. Cloudflare treats it as a preference: a bucket asked for `weur` can land in `eeur`. kbridge therefore never compares it, and it never causes drift. |
| `storageClass` | no | yes | `Standard` or `InfrequentAccess`: the default class of new objects. Changing it leaves existing objects in their class. Infrequent Access costs less to store but bills reads and has a minimum storage duration: see Cloudflare's R2 pricing. |

`status.atProvider` holds `jurisdiction` and `storageClass` as Cloudflare reports them.

## Examples

| File | Use |
|---|---|
| [`r2-bucket-minimal.yaml`](examples/r2-bucket-minimal.yaml) | A bucket with every default: drift reverted, bucket deleted with the resource. |
| [`r2-bucket-archive.yaml`](examples/r2-bucket-archive.yaml) | An EU archive bucket in Infrequent Access, kept when the resource is deleted. |
| [`r2-bucket.yaml`](examples/r2-bucket.yaml) | An EU bucket whose drift is reported and left alone (`Alert`). |
| [`r2-bucket-adopt.yaml`](examples/r2-bucket-adopt.yaml) | A bucket created outside kbridge and taken over with the `kbridge.io/external-name` annotation. |

The examples use the namespace `web` and the `ProviderConfig` `cloudflare-prod`. Rename the buckets: names are unique per account.

```bash
kubectl apply -f docs/examples/r2-bucket-minimal.yaml
kubectl -n web get buckets.r2.cloudflare.kbridge.io
```

The adoption example needs the bucket to exist first. Otherwise the resource keeps reporting `ReconcileError` with "not found; it may not be visible yet": remove the annotation to let kbridge create the bucket instead.

## Checking a bucket on the Cloudflare side

Wrangler shows what kbridge reads. Add `-J eu` for a bucket in the EU jurisdiction:

```bash
npx wrangler r2 bucket info acme-web-archive -J eu
```

To try drift handling, change the storage class outside kbridge, then trigger a sync by changing any annotation of the resource:

```bash
npx wrangler r2 bucket update storage-class acme-web-archive -s Standard -J eu
kubectl -n web annotate buckets.r2.cloudflare.kbridge.io archive example/sync="$(date +%s)" --overwrite
```

The resource gets a `DriftDetected` event, "changed outside kbridge: storageClass; drift policy Reapply", and the storage class goes back to `InfrequentAccess`.

## API behaviour to expect

| Situation | Cloudflare answer | What kbridge does |
|---|---|---|
| Invalid or malformed token | HTTP 400, error 9106 "Authentication failed" | `Synced=False` with `APIError` and the Cloudflare message. No retry before the next sync. |
| Recreating a bucket less than a minute after its deletion | HTTP 409, error 10073 "same-name recreation is blocked" | `Ready=False` with `ExternallyDeleted`, `Synced=False` with `APIError`. The next sync creates the bucket. |
| Deleting a bucket that still holds objects | HTTP 409, error 10008 "The bucket you tried to delete is not empty" | The resource stays in deletion with `APIError`. Empty the bucket, or set `deletionPolicy: Orphan` to release the resource and keep the bucket. |
| A bucket with the same name already exists | Found by the first read | `Synced=False` with `AlreadyExists`, no create. Set the `kbridge.io/external-name` annotation to adopt it. |
