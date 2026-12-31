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
