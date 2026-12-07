# Cloudflare DNS records

The `cloudflare/dns-record` descriptor manages DNS records of a Cloudflare zone as `Record.dns.cloudflare.kbridge.io` resources. It has run against the real Cloudflare API, driven by the `IngressDNS` example below on a local cluster.

## Prerequisites

- The zone ID: in the dashboard, on the overview page of the domain, under API.
- An API token with the permission *Zone > DNS > Edit*, limited to the zones kbridge manages. The `ProviderConfig` and the Secret are set up as for [R2 buckets](cloudflare-r2.md#credentials); a token can hold both permissions.

## Record fields

| Field | Required | Mutable | Description |
|---|---|---|---|
| `zoneId` | yes | no | ID of the zone, 32 hexadecimal characters. |
| `name` | yes | yes | Full lowercase name, such as `www.example.com` or `*.example.com`. Cloudflare answers with the full name, so a short name such as `www` would always look different. |
| `type` | yes | no | `A`, `AAAA`, `CNAME`, `TXT`, `MX` or `NS`. |
| `content` | yes | yes | Address, target or text of the record. |
| `ttl` | no | yes | `1` for automatic, or 60 to 86400 seconds. A proxied record always has an automatic TTL: the API server refuses another value. |
| `proxied` | no | yes | Proxy the traffic through Cloudflare. Only for `A`, `AAAA` and `CNAME`. |
| `priority` | for `MX` | yes | 0 to 65535. |
| `comment` | no | yes | Up to 100 characters. |

A field left out is not managed: kbridge neither sets it nor reports a change made to it elsewhere.

## Identifiers

Cloudflare assigns the record ID at creation, and kbridge stores it in the `kbridge.io/external-name` annotation. Two consequences:

- kbridge cannot find an existing record by its name. To manage a record created elsewhere, set the annotation to its ID, which the dashboard shows in the record details. Without it, kbridge creates a new record: Cloudflare refuses a second CNAME on the same name, but accepts a second A record.
- A create interrupted before kbridge recorded the ID stops with `CreatePending`, as described in [Interrupted creates](operating.md#interrupted-creates).

When someone deletes the record and the drift policy is `Reapply`, kbridge creates a new one and records its new ID.

## Examples

| File | Use |
|---|---|
| [`cloudflare-dns-record.yaml`](examples/cloudflare-dns-record.yaml) | A proxied CNAME with a comment. |
| [`kro/ingress-dns-rgd.yaml`](examples/kro/ingress-dns-rgd.yaml) and [`kro/ingress-dns.yaml`](examples/kro/ingress-dns.yaml) | An `IngressDNS` type that watches an existing Ingress and keeps a record on its host. |

## Following an Ingress with kro

The `IngressDNS` example builds a type with kro that publishes the host of an Ingress deployed by anything else, such as Helm or Argo CD:

1. kro reads the Ingress through `externalRef`, and never changes it.
2. The `Record` takes the name from the first host of the Ingress, and the content from its load balancer: a CNAME for a host name, an A record for an IP address.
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

The record type is immutable. When the load balancer switches between a host name and an IP address, the API server refuses the change from CNAME to A: the instance reports `type is immutable` and the record keeps its previous content. Delete and create the instance again to change the type.

For every Ingress of a cluster, rather than chosen ones, external-dns is the dedicated tool. It only touches the records it owns, so it can share a zone with kbridge.
