# UniFi port forwards

The `unifi/port-forward` descriptor manages the port forwards of a UniFi gateway, such as a UDM Pro, as `PortForward.nat.unifi.kbridge.io` resources.

The official UniFi Network API has no port forward, up to Network 11.1.69. This descriptor therefore uses the private API of the Network application, the one its web interface calls. Know what that means before you use it :

- UniFi does not document this API and may change it in any release. A change can break the descriptor, or make it send a rule the gateway reads differently.
- kbridge authenticates with the API key of the official API. Gateways and versions differ on whether the private API accepts that key. [Check the key](#check-the-key) before you create a resource.
- A port forward opens the local network to the internet. Try the descriptor with a rule that is disabled, on a port that nothing uses.

## Setup

The Secret is the one of the other UniFi descriptors : create it once. The private API has its own `ProviderConfig`, because its address differs : `spec.endpoint` is the address of the gateway followed by `/proxy/network/api`, and `values.siteName` is the short name of the site, `default` for the first site of a gateway.

```bash
# The API key goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs UNIFI_KEY
printf '%s' "$UNIFI_KEY" | kubectl -n kbridge create secret generic unifi-api-key --from-file=value=/dev/stdin
unset UNIFI_KEY
```

Apply this file with `kubectl apply -f` once its values are yours :

```yaml
# The endpoint is the address of the gateway followed by the path of the private API of the Network application.
# The API key comes from the Secret kbridge/unifi-api-key (key value); unifi/port-forward reads the site from values.siteName.
apiVersion: kbridge.io/v1alpha1
kind: ProviderConfig
metadata:
  name: unifi-home-private
spec:
  provider: unifi
  allowedNamespaces: [web]
  endpoint: https://unifi.example.internal/proxy/network/api
  credentials:
    source: Secret
    secretRef:
      name: unifi-api-key
  values:
    siteName: default
```

The gateway, its certificate and the API key are those of [UniFi DNS records](unifi-dns.md#prerequisites).

## Check the key

List the port forwards with the key. A JSON answer whose `meta.rc` is `ok` shows that the private API accepts the key for reads :

```bash
curl -k -H "X-API-KEY: $(kubectl -n kbridge get secret unifi-api-key -o jsonpath='{.data.value}' | base64 -d)" \
  https://192.168.1.1/proxy/network/api/s/default/rest/portforward
```

A `401` or a `403` means the gateway refuses the key on the private API : kbridge cannot manage port forwards on it. An answer to this read does not prove that writes pass. Create one disabled `PortForward` and check its `Ready` condition before you rely on the descriptor.

## PortForward fields

| Field | Required | Description |
|---|---|---|
| `name` | yes | Name of the rule. |
| `protocol` | yes | `tcp`, `udp` or `tcp_udp`. |
| `port` | yes | Port on the WAN side, as a string : a port such as `"443"`, a range such as `"8000-8100"`, or several of them separated by commas. |
| `forwardIp` | yes | IPv4 address of the host that receives the traffic. |
| `forwardPort` | yes | Port on that host, written as `port`. |
| `interface` | no | `wan`, `wan2`, `both` or `all`. kbridge creates a rule on `wan`. |
| `enabled` | no | kbridge creates a rule enabled. |
| `logging` | no | Created `false`. |

A field left out is not managed : kbridge neither sets it nor reports a change made to it elsewhere.

Not managed :

- The limit on sources. kbridge creates a rule that any source may use, and an update sends back the limit that the rule has. Set it in the UniFi interface.
- The firewall. Recent versions of UniFi Network allow the forwarded traffic by themselves; check the policies of the gateway after the first rule.

## Identifiers

UniFi assigns the identifier of each rule, and kbridge stores it in the `kbridge.io/external-name` annotation. Set the annotation to manage a rule created elsewhere : the list that [Check the key](#check-the-key) prints gives the identifier as `_id`. A create interrupted before kbridge recorded the identifier stops with `CreatePending`, as described in [Interrupted creates](operating.md#interrupted-creates).

kbridge reads the whole list of rules at each sync, and treats a rule that the list does not hold as deleted.

## Examples

| File | Use |
|---|---|
| [`providerconfig-unifi-private.yaml`](examples/providerconfig-unifi-private.yaml) | The address of the private API, the API key and the site name. |
| [`unifi-port-forward.yaml`](examples/unifi-port-forward.yaml) | Port 443 of the first WAN forwarded to a reverse proxy. |

## A published service with kro

A service opened to the internet needs two things on the gateway : a port forward, and a local record so that the devices of the house reach it by its public name without leaving the network. The `PublishedService` example creates both.

### `kro/published-service.yaml`

Port 443 of the gateway goes to a reverse proxy, and `www.example.com` resolves to the proxy on the local network.

```yaml
# This instance opens port 443 of the gateway to a reverse proxy, and gives its public name the local address of the proxy.
apiVersion: kro.run/v1alpha1
kind: PublishedService
metadata:
  name: web
  namespace: web
spec:
  host: www.example.com
  address: 192.168.1.20
  port: "443"
  targetPort: "8443"
```

### `kro/published-service-rgd.yaml`

The definition of the type.

```yaml
# This PublishedService API opens a service of the local network to the internet: the gateway forwards a WAN port to it,
# and a local record gives its public name the local address, so that the devices of the house reach it without leaving the network.
apiVersion: kro.run/v1alpha1
kind: ResourceGraphDefinition
metadata:
  name: published-service
spec:
  schema:
    apiVersion: v1alpha1
    kind: PublishedService
    spec:
      host: string | required=true description="Public name of the service, which the local network resolves to its local address"
      address: string | required=true description="Local IPv4 address of the service"
      port: string | required=true description="Port that the gateway opens on its WAN"
      targetPort: string | required=true description="Port of the service on the local network"
      providerConfig: string | default="unifi-home" description="ProviderConfig of the UniFi gateway"
      privateProviderConfig: string | default="unifi-home-private" description="ProviderConfig of the private API, which holds the port forwards"
  resources:
    - id: forward
      template:
        apiVersion: nat.unifi.kbridge.io/v1alpha1
        kind: PortForward
        metadata:
          name: ${schema.metadata.name}
          namespace: ${schema.metadata.namespace}
        spec:
          providerConfigRef: ${schema.spec.privateProviderConfig}
          forProvider:
            name: ${schema.metadata.name}
            protocol: tcp
            port: ${schema.spec.port}
            forwardIp: ${schema.spec.address}
            forwardPort: ${schema.spec.targetPort}
    - id: record
      template:
        apiVersion: dns.unifi.kbridge.io/v1alpha1
        kind: Record
        metadata:
          name: ${schema.metadata.name}
          namespace: ${schema.metadata.namespace}
        spec:
          providerConfigRef: ${schema.spec.providerConfig}
          forProvider:
            name: ${schema.spec.host}
            type: A
            content: ${schema.spec.address}
            ttl: 300
```

```bash
kubectl apply -f docs/examples/kro/rbac.yaml
kubectl apply -f docs/examples/kro/published-service-rgd.yaml
kubectl apply -f docs/examples/kro/published-service.yaml
kubectl -n web get portforwards.nat.unifi.kbridge.io,records.dns.unifi.kbridge.io
```

| Field | Default | Description |
|---|---|---|
| `host` | required | Public name of the service. |
| `address` | required | Local IPv4 address of the service. |
| `port` | required | Port that the gateway opens on its WAN, as a string. |
| `targetPort` | required | Port of the service on the local network, as a string. |
| `providerConfig` | `unifi-home` | `ProviderConfig` of the gateway, for the record. |
| `privateProviderConfig` | `unifi-home-private` | `ProviderConfig` of the private API, for the port forward. |

The port forward accepts any source address. To limit the sources, edit the rule in the UniFi interface : kbridge leaves that setting as it is.
