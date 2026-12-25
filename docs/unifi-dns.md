# UniFi DNS records

The `unifi/dns-record` descriptor manages the local DNS records of a UniFi gateway, such as a UDM Pro, as `Record.dns.unifi.kbridge.io` resources. It uses the official UniFi Network API and has run against a real UDM Pro on Network 11.1.61: an A record created, updated, reverted after a change in the UniFi interface, and deleted. The other record types follow the API specification and have not run against a gateway yet.

## Setup

Create the Secret, then the `ProviderConfig` that names it. `spec.endpoint` is the address of the gateway followed by `/proxy/network/integration/v1`, and `values.siteId` is the site ID that [Prerequisites](#prerequisites) shows how to list once the Secret exists.

```bash
# The API key goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs UNIFI_KEY
printf '%s' "$UNIFI_KEY" | kubectl -n kbridge create secret generic unifi-api-key --from-file=value=/dev/stdin
unset UNIFI_KEY
```

Apply this file with `kubectl apply -f` once its values are yours:

```yaml
# The endpoint is the address of the gateway followed by the path of the Network API.
# The API key comes from the Secret kbridge/unifi-api-key (key value); the UniFi descriptors read the site from values.siteId.
apiVersion: kbridge.io/v1alpha1
kind: ProviderConfig
metadata:
  name: unifi-home
spec:
  provider: unifi
  allowedNamespaces: [web]
  endpoint: https://unifi.example.internal/proxy/network/integration/v1
  credentials:
    source: Secret
    secretRef:
      name: unifi-api-key
  values:
    siteId: REPLACE_WITH_SITE_ID
```


## Prerequisites

- UniFi Network 10.1 or later, which serves DNS policies in its [official API](https://developer.ui.com).
- The address of the gateway, which goes in `spec.endpoint` of the `ProviderConfig`, followed by `/proxy/network/integration/v1`.
- A decision on the certificate. A new gateway has a self-signed certificate for the name `unifi.local`, which kbridge refuses. Install a trusted certificate on the gateway, or set `insecureSkipTLSVerify: true` in the `ProviderConfig` on a network you trust, as [Self-hosted APIs](operating.md#self-hosted-apis) explains.
- An API key, created in the Network application under *Settings > Control Plane > Integrations*. It goes in the Secret of [Setup](#setup).
- The site ID, which the API lists with that key once the Secret exists:

  ```bash
  curl -k -H "X-API-KEY: $(kubectl -n kbridge get secret unifi-api-key -o jsonpath='{.data.value}' | base64 -d)" \
    https://192.168.1.1/proxy/network/integration/v1/sites
  ```

## Record fields

| Field | Required | Mutable | Description |
|---|---|---|---|
| `name` | yes | yes | Full lowercase name, such as `nas.home.arpa`, up to 127 characters. |
| `type` | yes | no | `A`, `AAAA`, `CNAME`, `TXT` or `MX`. |
| `content` | yes | yes | An IPv4 address for `A`, a canonical IPv6 address such as `2001:db8::1` for `AAAA`, a lowercase host name without a final dot for `CNAME` and `MX`, up to 1024 characters of text for `TXT`. A `CNAME` cannot point to its own name. |
| `ttl` | for `A`, `AAAA` and `CNAME` | yes | 0 to 604800 seconds. `TXT` and `MX` records have none. |
| `priority` | for `MX` | yes | 0 to 65535. Only for `MX`. |
| `enabled` | no | yes | `false` keeps the record without serving it. kbridge creates a record enabled. |

A field left out is not managed: kbridge neither sets it nor reports a change made to it elsewhere.

Not managed: `SRV` records and forwarded domains.

## Identifiers

UniFi assigns the record ID at creation, and kbridge stores it in the `kbridge.io/external-name` annotation. Two consequences:

- kbridge does not look for an existing record by its name unless asked. To manage a record created elsewhere, set `kbridge.io/adopt: name,type` on the resource, and kbridge takes over the record that has this name and this type: see [Adopting by fields](operating.md#adopting-by-fields). Or set `kbridge.io/external-name` to its ID, which the list of DNS policies of the API gives. Without either, kbridge tries to create a new record, which the gateway refuses when one with the same properties exists.
- A create interrupted before kbridge recorded the ID stops with `CreatePending`, as described in [Interrupted creates](operating.md#interrupted-creates).

When someone deletes the record and the drift policy is `Reapply`, kbridge creates a new one and records its new ID.

## Examples

| File | Use |
|---|---|
| [`providerconfig-unifi.yaml`](examples/providerconfig-unifi.yaml) | The address of the gateway, the API key and the site ID. |
| [`unifi-dns-record.yaml`](examples/unifi-dns-record.yaml) | An A record for a host of the local network. |
| [`kro/ingress-local-dns-rgd.yaml`](examples/kro/ingress-local-dns-rgd.yaml) and [`kro/ingress-local-dns.yaml`](examples/kro/ingress-local-dns.yaml) | An `IngressLocalDNS` type that watches an existing Ingress and keeps a record on its host. |

## Following an Ingress with kro

The `IngressLocalDNS` example builds a type with kro that publishes, on the local network, the host of an Ingress deployed by anything else, such as Helm or Argo CD:

1. kro reads the Ingress through `externalRef`, and never changes it.
2. The `Record` takes the name from the first host of the Ingress, and the content from its load balancer: a CNAME for a host name, an A record for an IP address.
3. When the host or the address changes, kro updates the `Record`, and kbridge sends the change to the gateway. A changed host renames the record in place.

```bash
kubectl apply -f docs/examples/kro/rbac.yaml
kubectl apply -f docs/examples/kro/ingress-local-dns-rgd.yaml
kubectl apply -f docs/examples/kro/ingress-local-dns.yaml
```

[`rbac.yaml`](examples/kro/rbac.yaml) lets kro read Ingresses, without write access, when kro runs with `rbac.mode=aggregation`. See [Composing with kro](composing-with-kro.md) for the installation.

The record type is immutable. When the load balancer switches between a host name and an IP address, the API server refuses the change from CNAME to A: delete and create the instance again to change the type.

The test suite checks the template of this example against the generated CRD; the example has not run with kro against a gateway yet.
