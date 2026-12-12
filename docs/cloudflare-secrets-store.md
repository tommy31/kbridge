# Cloudflare Secrets Store

The `cloudflare/secrets-store-secret` descriptor manages secrets of the Cloudflare Secrets Store as `StoreSecret.secretsstore.cloudflare.kbridge.io` resources. Workers and AI Gateway read these secrets through a binding. The value comes from a Kubernetes Secret: it never appears in the resource. The descriptor has run against the real Cloudflare API, driven by the kro example below on a local cluster.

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

- The store ID. An account has one store, created with the first secret in the dashboard or with `wrangler secrets-store store create`. List it with the API token:

  ```bash
  curl -s -H "Authorization: Bearer $CLOUDFLARE_API_TOKEN" \
    "https://api.cloudflare.com/client/v4/accounts/<account-id>/secrets_store/stores"
  ```

- An API token with the permission *Account > Secrets Store > Edit*. The `ProviderConfig` sets `accountId` and the token Secret as for [R2 buckets](cloudflare-r2.md#setup); a token can hold both permissions.

## The value

The value lives in a Kubernetes Secret of the namespace of the resource. Its owner allows kbridge to send it with an annotation:

```bash
read -rs VALUE
printf '%s' "$VALUE" | kubectl -n web create secret generic api-key --from-file=value=/dev/stdin
kubectl -n web annotate secret api-key kbridge.io/allow-export=true
```

Without the annotation, the resource stops with `SecretError`: creating a `StoreSecret` is not enough to export a Secret its author cannot read.

kbridge reads the Secret on every sync, every two minutes for this kind, without a cache. When the Secret changes, it sends the new value at the next sync; annotate the resource to send it at once. It stores the version of the Secret in `status.secretVersions`, never the value.

Cloudflare never returns a value, through the API or the dashboard. kbridge therefore cannot see a value changed in Cloudflare: the next change of the Kubernetes Secret overwrites it.

## Secret fields

| Field | Required | Mutable | Description |
|---|---|---|---|
| `storeId` | yes | no | ID of the store, 32 hexadecimal characters. |
| `name` | yes | no | Name of the secret, as the Worker binding uses it: letters, digits, `_` and `-`. Cloudflare keeps its case. |
| `scopes` | yes | yes | Services that may use the secret: `workers`, `ai_gateway`, `dex`, `access`, `containers`, `websearch`, `agents`. The order does not matter. |
| `comment` | no | yes | Free text. |
| `valueSecretRef` | yes | yes | `name` and `key` of the value in a Secret of the same namespace. |

The name is immutable because the API cannot rename a secret. To rename one, create a new resource.

## Identifiers

Cloudflare assigns the secret ID at creation, and kbridge stores it in the `kbridge.io/external-name` annotation. As for [DNS records](cloudflare-dns.md#identifiers):

- To manage a secret created elsewhere, set the annotation to its ID. kbridge then sends the value of the Kubernetes Secret at the first sync, since it cannot know the current one.
- Without the annotation, a secret with the same name makes the create fail with `secret_name_already_exists`.
- A create interrupted before kbridge recorded the ID stops with `CreatePending`, as described in [Interrupted creates](operating.md#interrupted-creates).

## Examples

| File | Use |
|---|---|
| [`cloudflare-store-secret.yaml`](examples/cloudflare-store-secret.yaml) | A secret for Workers, from the key `value` of the Secret `api-key`. |
| [`kro/worker-secret-rgd.yaml`](examples/kro/worker-secret-rgd.yaml) and [`kro/worker-secret.yaml`](examples/kro/worker-secret.yaml) | A `WorkerSecret` type that publishes a key of a Secret and writes the store and secret names to a ConfigMap, for the binding of the Worker. |

The kro instance names the Secret, never the value, so kro needs no access to Secrets. In the Worker configuration, the binding uses the store ID and the secret name:

```toml
[[secrets_store_secrets]]
binding = "API_KEY"
store_id = "<store-id>"
secret_name = "API_KEY"
```

## API behaviour to expect

Seen on the real API:

| Situation | Cloudflare answer | What kbridge does |
|---|---|---|
| A secret with the same name exists | HTTP 400, error 1003 `secret_name_already_exists` | `Synced=False` with `APIError`. Set the `kbridge.io/external-name` annotation to adopt it. |
| Empty value | HTTP 400, error 1001 `secret_value_empty` | `Synced=False` with `APIError`. |
| Secret ID unknown | HTTP 404, error 1001 `secret_not_found` | The secret counts as absent: kbridge creates it again under `Reapply`, or ends the deletion. |
| Read after a create or an update | `status` is `pending`, then `active` | Not managed: kbridge does not wait for `active`. |
| Scopes | Returned sorted | Compared regardless of order. |
