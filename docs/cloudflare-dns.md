# Cloudflare DNS records

The `cloudflare/dns-record` descriptor manages DNS records of a Cloudflare zone as `Record.dns.cloudflare.kbridge.io` resources. It has run against the real Cloudflare API, driven by the `IngressDNS` example below on a local cluster.

## Setup

These five steps go from the chart to a first DNS record. Paste each block after you replace the example values with yours.

### 1. Install the provider

The chart installs the CRDs and the controllers of the providers that `providers` lists. On a release that already runs, name every provider you use : the value replaces the list.

```bash
helm upgrade --install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.8.0 \
  --namespace kbridge --create-namespace --set 'providers={cloudflare/dns-record}'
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

### 4. Create a first DNS record

The namespace must be one that the `ProviderConfig` allows.

```bash
kubectl create namespace web
```

Save this manifest as `cloudflare-dns-record.yaml`, with your own values :

```yaml
# Cloudflare assigns the identifier of this proxied CNAME, which kbridge stores in the kbridge.io/external-name annotation.
apiVersion: dns.cloudflare.kbridge.io/v1alpha1
kind: Record
metadata:
  name: www
  namespace: web
spec:
  providerConfigRef: cloudflare-prod
  forProvider:
    zoneId: 0123456789abcdef0123456789abcdef
    name: www.example.com
    type: CNAME
    content: acme-web.pages.dev
    proxied: true
    comment: managed by kbridge
```

```bash
kubectl apply -f cloudflare-dns-record.yaml
```

### 5. Check the result

```bash
kubectl -n web get records.dns.cloudflare.kbridge.io
```

```text
NAME   READY   SYNCED   EXTERNAL-NAME                      AGE
www    True    True     372e67954025e0ba6aaa6d586b9e0b59   30s
```

`SYNCED` says that the last sync succeeded, and `READY` that the object exists. When one stays `False`, the reason is in the conditions, which [Status](operating.md#status) lists :

```bash
kubectl -n web describe records.dns.cloudflare.kbridge.io www
```

## Prerequisites

- The zone ID : in the dashboard, on the overview page of the domain, under API.
- An API token with the permission *Zone > DNS > Edit*, limited to the zones kbridge manages. The `ProviderConfig` and the Secret are set up as for [R2 buckets](cloudflare-r2.md#setup); a token can hold both permissions.

## Record fields

| Field | Required | Mutable | Description |
|---|---|---|---|
| `zoneId` | yes | no | ID of the zone, 32 hexadecimal characters. |
| `name` | yes | yes | Full lowercase name, such as `www.example.com` or `*.example.com`. Cloudflare answers with the full name, so a short name such as `www` would always look different. |
| `type` | yes | no | `A`, `AAAA`, `CNAME`, `TXT`, `MX` or `NS`. |
| `content` | yes | yes | Address, target or text of the record, in the form Cloudflare answers with. |
| `ttl` | no | yes | `1` for automatic, or 60 to 86400 seconds (30 on Enterprise zones). A value other than `1` needs `proxied: false`. |
| `proxied` | no | yes | Proxy the traffic through Cloudflare. Only for `A`, `AAAA` and `CNAME`. |
| `priority` | for `MX` | yes | 0 to 65535. Only for `MX`. |
| `comment` | no | yes | 1 to 100 characters on Free zones, 500 on paid zones, without control characters such as a new line. |

- `content` takes an IPv4 address for `A`, a canonical IPv6 address such as `2001:db8::1` for `AAAA`, and a lowercase host name without a final dot for `CNAME`, `MX` and `NS`. A `CNAME` cannot point to its own name.

A field left out is not managed : kbridge neither sets it nor reports a change made to it elsewhere.

The API server refuses a spec in any other form, because Cloudflare would answer with the normal form and the record would always look different.

## Proxy

Only `A`, `AAAA` and `CNAME` records can be proxied, wildcard records included. A proxied record always has an automatic TTL : Cloudflare replaces any other value with `1` without an error. kbridge therefore accepts a TTL other than `1` only when `proxied` is `false`, which also lets it revert a proxy turned on in the dashboard : that change sets the TTL to automatic, and kbridge restores both fields. Turning the proxy off keeps the automatic TTL until the spec sets one.

Cloudflare refuses to proxy a private address, such as `10.0.0.1`, with error 9003. The resource then reports the error in `Synced`.

Not managed : tags (paid plans), the `ipv4_only` and `ipv6_only` settings of proxied records (Enterprise), and the per-record CNAME flattening (paid plans). Cloudflare refuses them on a Free zone.

## Identifiers

Cloudflare assigns the record ID at creation, and kbridge stores it in the `kbridge.io/external-name` annotation. Two consequences :

- kbridge cannot find an existing record by its name. To manage a record created elsewhere, set the annotation to its ID, which the dashboard shows in the record details. Without it, kbridge creates a new record : Cloudflare refuses a second CNAME on the same name, but accepts a second A record.
- A create interrupted before kbridge recorded the ID stops with `CreatePending`, as described in [Interrupted creates](operating.md#interrupted-creates).

When someone deletes the record and the drift policy is `Reapply`, kbridge creates a new one and records its new ID.

## Examples

These files are in [`docs/examples`](examples/), and the test suite validates each of them against the generated CRDs.

### `cloudflare-dns-record.yaml`

A proxied CNAME with a comment.

```yaml
# Cloudflare assigns the identifier of this proxied CNAME, which kbridge stores in the kbridge.io/external-name annotation.
apiVersion: dns.cloudflare.kbridge.io/v1alpha1
kind: Record
metadata:
  name: www
  namespace: web
spec:
  providerConfigRef: cloudflare-prod
  forProvider:
    zoneId: 0123456789abcdef0123456789abcdef
    name: www.example.com
    type: CNAME
    content: acme-web.pages.dev
    proxied: true
    comment: managed by kbridge
```

### With kro

- [`kro/ingress-dns-rgd.yaml`](examples/kro/ingress-dns-rgd.yaml) and [`kro/ingress-dns.yaml`](examples/kro/ingress-dns.yaml): An `IngressDNS` type that watches an existing Ingress and keeps a record on its host.

## API behaviour to expect

Seen on the real API, on a Free zone :

| Situation | Cloudflare answer | What kbridge does |
|---|---|---|
| A TTL sent with a proxied record | HTTP 200, TTL set to `1` | Not reachable : the API server refuses the spec. |
| Proxy turned on in the dashboard | TTL set to `1` | Under `Reapply`, restores `proxied` and `ttl` at the next sync. |
| Comment removed in the dashboard | `"comment": null` | Under `Reapply`, sets the comment again. |
| Proxy on a private address | HTTP 400, error 9003 | `Synced=False` with `APIError` and the Cloudflare message. |
| Proxy on a `TXT`, `MX` or `NS` record | HTTP 400, error 9004 | Not reachable : the API server refuses the spec. |
| Comment over the plan limit | HTTP 400, error 9313 | `Synced=False` with `APIError`. |
| Record ID unknown | HTTP 404, error 81044 | The record counts as absent : kbridge creates it again under `Reapply`, or ends the deletion. |

## Following an Ingress with kro

The `IngressDNS` example builds a type with kro that publishes the host of an Ingress deployed by anything else, such as Helm or Argo CD :

1. kro reads the Ingress through `externalRef`, and never changes it.
2. The `Record` takes the name from the first host of the Ingress, and the content from its load balancer : a CNAME for a host name, an A record for an IP address.
3. The `dns.kbridge.io/proxied` annotation of the Ingress overrides the proxy setting of the instance. Annotations are strings, so the expression compares it with `"true"`.
4. When the host, the address or the annotation changes, kro updates the `Record`, and kbridge sends the change to Cloudflare. A changed host renames the record in place.

```bash
kubectl apply -f docs/examples/kro/rbac.yaml
kubectl apply -f docs/examples/kro/ingress-dns-rgd.yaml
kubectl apply -f docs/examples/kro/ingress-dns.yaml
kubectl -n web annotate ingress web dns.kbridge.io/proxied=false --overwrite
```

[`rbac.yaml`](examples/kro/rbac.yaml) lets kro read Ingresses, without write access, when kro runs with `rbac.mode=aggregation`. See [Composing with kro](composing-with-kro.md) for the installation.

On a local cluster with kro 0.10, a change of the load balancer, the host or the annotation reached Cloudflare within two seconds. kro also resyncs periodically, which catches a missed change later.

The record type is immutable. When the load balancer switches between a host name and an IP address, the API server refuses the change from CNAME to A : the instance reports `type is immutable` and the record keeps its previous content. Delete and create the instance again to change the type.

For every Ingress of a cluster, rather than chosen ones, external-dns is the dedicated tool. It only touches the records it owns, so it can share a zone with kbridge.
