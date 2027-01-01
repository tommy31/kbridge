# UniFi DNS records

The `unifi/dns-record` descriptor manages the local DNS records of a UniFi gateway, such as a UDM Pro, as `Record.dns.unifi.kbridge.io` resources. It uses the official UniFi Network API.

## Setup

These five steps go from the chart to a first DNS record. Paste each block after you replace the example values with yours.

### 1. Install the provider

The chart installs the CRDs and the controllers of the providers that `providers` lists. On a release that already runs, name every provider you use : the value replaces the list.

```bash
helm upgrade --install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.10.0 \
  --namespace kbridge --create-namespace --set 'providers={unifi/dns-record}'
```

[Installing with Helm](helm.md) has the other values.

### 2. Store the credentials

The API key goes in a Secret of the controller namespace.

```bash
# The API key goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs UNIFI_KEY
printf '%s' "$UNIFI_KEY" | kubectl -n kbridge create secret generic unifi-api-key --from-file=value=/dev/stdin
unset UNIFI_KEY
```

### 3. Create the ProviderConfig

`spec.endpoint` is the address of the gateway followed by `/proxy/network/integration/v1`, and `values.siteId` is the site ID that [Prerequisites](#prerequisites) shows how to list once the Secret exists. Save this file, set its values, then apply it with `kubectl apply -f` :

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

### 4. Create a first DNS record

The namespace must be one that the `ProviderConfig` allows.

```bash
kubectl create namespace web
```

Save this manifest as `unifi-dns-record.yaml`, with your own values :

```yaml
# UniFi assigns the identifier of this local A record, which kbridge stores in the kbridge.io/external-name annotation.
apiVersion: dns.unifi.kbridge.io/v1alpha1
kind: Record
metadata:
  name: nas
  namespace: web
spec:
  providerConfigRef: unifi-home
  forProvider:
    name: nas.home.arpa
    type: A
    content: 192.168.1.10
    ttl: 300
```

```bash
kubectl apply -f unifi-dns-record.yaml
```

### 5. Check the result

```bash
kubectl -n web get records.dns.unifi.kbridge.io
```

```text
NAME   READY   SYNCED   EXTERNAL-NAME                          AGE
nas    True    True     6f1c2d3e-8a4b-4c5d-9e6f-0a1b2c3d4e5f   30s
```

`SYNCED` says that the last sync succeeded, and `READY` that the object exists. When one stays `False`, the reason is in the conditions, which [Status](operating.md#status) lists :

```bash
kubectl -n web describe records.dns.unifi.kbridge.io nas
```

## Prerequisites

- UniFi Network 10.1 or later, which serves DNS policies in its [official API](https://developer.ui.com).
- The address of the gateway, which goes in `spec.endpoint` of the `ProviderConfig`, followed by `/proxy/network/integration/v1`.
- Trust the gateway certificate. A new gateway has a self-signed certificate for the name `unifi.local`, which kbridge refuses. Install a trusted certificate on the gateway, or set `insecureSkipTLSVerify: true` in the `ProviderConfig` on a network you trust, as [Self-hosted APIs](operating.md#self-hosted-apis) explains.
- An API key, created in the Network application under *Settings > Control Plane > Integrations*. It goes in the Secret of [Setup](#setup).
- The site ID, which the API lists with that key once the Secret exists :

  ```bash
  curl -k -H "X-API-KEY: $(kubectl -n kbridge get secret unifi-api-key -o jsonpath='{.data.value}' | base64 -d)" \
    https://192.168.1.1/proxy/network/integration/v1/sites
  ```

## Record fields

| Field | Required | Mutable | Description |
|---|---|---|---|
| `name` | yes | yes | Full lowercase name, such as `nas.home.arpa`, up to 127 characters. |
| `type` | yes | no | `A`, `AAAA`, `CNAME`, `TXT` or `MX`. |
| `content` | yes | yes | Address, target or text of the record. |
| `ttl` | for `A`, `AAAA` and `CNAME` | yes | 0 to 604800 seconds. `TXT` and `MX` records have none. |
| `priority` | for `MX` | yes | 0 to 65535. Only for `MX`. |
| `enabled` | no | yes | `false` keeps the record without serving it. kbridge creates a record enabled. |

- `content` takes an IPv4 address for `A`, a canonical IPv6 address such as `2001:db8::1` for `AAAA`, a lowercase host name without a final dot for `CNAME` and `MX`, and up to 1024 characters of text for `TXT`. A `CNAME` cannot point to its own name.

A field left out is not managed : kbridge neither sets it nor reports a change made to it elsewhere.

Not managed : `SRV` records and forwarded domains.

## Identifiers

UniFi assigns the record ID at creation, and kbridge stores it in the `kbridge.io/external-name` annotation. Two consequences :

- kbridge does not look for an existing record by its name unless asked. To manage a record created elsewhere, set `kbridge.io/adopt: name,type` on the resource, and kbridge takes over the record that has this name and this type : see [Adopting by fields](operating.md#adopting-by-fields). Or set `kbridge.io/external-name` to its ID, which the list of DNS policies of the API gives. Without either, kbridge tries to create a new record, which the gateway refuses when one with the same properties exists.
- A create interrupted before kbridge recorded the ID stops with `CreatePending`, as described in [Interrupted creates](operating.md#interrupted-creates).

When someone deletes the record and the drift policy is `Reapply`, kbridge creates a new one and records its new ID.

## Examples

These files are in [`docs/examples`](examples/).

### `unifi-dns-record.yaml`

An A record for a host of the local network.

```yaml
# UniFi assigns the identifier of this local A record, which kbridge stores in the kbridge.io/external-name annotation.
apiVersion: dns.unifi.kbridge.io/v1alpha1
kind: Record
metadata:
  name: nas
  namespace: web
spec:
  providerConfigRef: unifi-home
  forProvider:
    name: nas.home.arpa
    type: A
    content: 192.168.1.10
    ttl: 300
```

### With kro

- [`kro/ingress-local-dns-rgd.yaml`](examples/kro/ingress-local-dns-rgd.yaml) and [`kro/ingress-local-dns.yaml`](examples/kro/ingress-local-dns.yaml): An `IngressLocalDNS` type that watches an existing Ingress and keeps a record on its host.
- [`kro/local-names-rgd.yaml`](examples/kro/local-names-rgd.yaml) and [`kro/local-names.yaml`](examples/kro/local-names.yaml) : A `LocalNames` type that names the services behind one reverse proxy.

## Names for the services of a home, with kro

Most services of a home sit behind one reverse proxy. The `LocalNames` example gives the proxy an A record and each service a CNAME to it, so that moving the proxy changes one address.

### `kro/local-names.yaml`

Three services behind the proxy at `192.168.1.20`. They answer on `nas.home.arpa`, `plex.home.arpa` and `grafana.home.arpa`.

```yaml
# This instance gives three services a name of the local network, all behind the reverse proxy at 192.168.1.20.
apiVersion: kro.run/v1alpha1
kind: LocalNames
metadata:
  name: home
  namespace: web
spec:
  proxy: proxy
  address: 192.168.1.20
  names: [nas, plex, grafana]
```

### `kro/local-names-rgd.yaml`

The definition of the type.

```yaml
# This LocalNames API names the services of a home behind one reverse proxy: an A record for the proxy,
# and a CNAME for each service. Moving the proxy then changes one address.
apiVersion: kro.run/v1alpha1
kind: ResourceGraphDefinition
metadata:
  name: local-names
spec:
  schema:
    apiVersion: v1alpha1
    kind: LocalNames
    spec:
      domain: string | default="home.arpa" description="Domain of the local network"
      proxy: string | required=true description="Host name of the reverse proxy, without the domain"
      address: string | required=true description="IPv4 address of the reverse proxy"
      names: '[]string | required=true description="Host names of the services, without the domain"'
      providerConfig: string | default="unifi-home" description="ProviderConfig of the UniFi gateway"
  resources:
    - id: proxy
      template:
        apiVersion: dns.unifi.kbridge.io/v1alpha1
        kind: Record
        metadata:
          name: ${schema.metadata.name}
          namespace: ${schema.metadata.namespace}
        spec:
          providerConfigRef: ${schema.spec.providerConfig}
          forProvider:
            name: ${schema.spec.proxy + "." + schema.spec.domain}
            type: A
            content: ${schema.spec.address}
            ttl: 300
    - id: aliases
      forEach:
        - service: ${schema.spec.names}
      template:
        apiVersion: dns.unifi.kbridge.io/v1alpha1
        kind: Record
        metadata:
          name: ${schema.metadata.name + "-" + service}
          namespace: ${schema.metadata.namespace}
        spec:
          providerConfigRef: ${schema.spec.providerConfig}
          forProvider:
            name: ${service + "." + schema.spec.domain}
            type: CNAME
            content: ${schema.spec.proxy + "." + schema.spec.domain}
            ttl: 300
```

```bash
kubectl apply -f docs/examples/kro/rbac.yaml
kubectl apply -f docs/examples/kro/local-names-rgd.yaml
kubectl apply -f docs/examples/kro/local-names.yaml
kubectl -n web get records.dns.unifi.kbridge.io
```

| Field | Default | Description |
|---|---|---|
| `domain` | `home.arpa` | Domain of the local network. |
| `proxy` | required | Host name of the reverse proxy, without the domain. |
| `address` | required | IPv4 address of the reverse proxy. |
| `names` | required | Host names of the services, without the domain. |
| `providerConfig` | `unifi-home` | `ProviderConfig` of the gateway. |

A name removed from the list deletes its record on the gateway.

## Following an Ingress with kro

The `IngressLocalDNS` example builds a type with kro that publishes, on the local network, the host of an Ingress deployed by anything else, such as Helm or Argo CD :

1. kro reads the Ingress through `externalRef`, and never changes it.
2. The `Record` takes the name from the first host of the Ingress, and the content from its load balancer : a CNAME for a host name, an A record for an IP address.
3. When the host or the address changes, kro updates the `Record`, and kbridge sends the change to the gateway. A changed host renames the record in place.

```bash
kubectl apply -f docs/examples/kro/rbac.yaml
kubectl apply -f docs/examples/kro/ingress-local-dns-rgd.yaml
kubectl apply -f docs/examples/kro/ingress-local-dns.yaml
```

[`rbac.yaml`](examples/kro/rbac.yaml) lets kro read Ingresses, without write access, when kro runs with `rbac.mode=aggregation`. See [Composing with kro](composing-with-kro.md) for the installation.

The record type is immutable. When the load balancer switches between a host name and an IP address, the API server refuses the change from CNAME to A : delete and create the instance again to change the type.
