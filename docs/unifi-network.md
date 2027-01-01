# UniFi networks and firewall

Five descriptors manage the network layer of a UniFi gateway, such as a UDM Pro, through the official UniFi Network API :

| Descriptor | Kind | Manages |
|---|---|---|
| `unifi/network` | `Network.network.unifi.kbridge.io` | A VLAN that the gateway routes, with its DHCP service. |
| `unifi/firewall-zone` | `Zone.firewall.unifi.kbridge.io` | A firewall zone. |
| `unifi/firewall-policy` | `Policy.firewall.unifi.kbridge.io` | A firewall policy from one zone to another. |
| `unifi/traffic-matching-list` | `TrafficMatchingList.firewall.unifi.kbridge.io` | A named list of addresses or ports, which policies use. |
| `unifi/acl-rule` | `Rule.acl.unifi.kbridge.io` | An ACL rule, which the switches enforce inside a network or between networks. |

Port forwards are not in the official API : [UniFi port forwards](unifi-port-forward.md) covers them.

The gateway, the API key and the site ID are those of [UniFi DNS records](unifi-dns.md#prerequisites).

## Setup

These five steps go from the chart to a first firewall zone. Paste each block after you replace the example values with yours.

### 1. Install the provider

The chart installs the CRDs and the controllers of the providers that `providers` lists. On a release that already runs, name every provider you use : the value replaces the list.

```bash
helm upgrade --install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.10.0 \
  --namespace kbridge --create-namespace --set 'providers={unifi}'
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

### 4. Create a first firewall zone

The namespace must be one that the `ProviderConfig` allows.

```bash
kubectl create namespace web
```

Save this manifest as `unifi-firewall-zone.yaml`, with your own values :

```yaml
# This zone leaves its membership to the networks, which name their zone.
apiVersion: firewall.unifi.kbridge.io/v1alpha1
kind: Zone
metadata:
  name: lab
  namespace: web
spec:
  providerConfigRef: unifi-home
  forProvider:
    name: Lab
```

```bash
kubectl apply -f unifi-firewall-zone.yaml
```

### 5. Check the result

```bash
kubectl -n web get zones.firewall.unifi.kbridge.io
```

```text
NAME   READY   SYNCED   EXTERNAL-NAME                          AGE
lab    True    True     6f1c2d3e-8a4b-4c5d-9e6f-0a1b2c3d4e5f   30s
```

`SYNCED` says that the last sync succeeded, and `READY` that the object exists. When one stays `False`, the reason is in the conditions, which [Status](operating.md#status) lists :

```bash
kubectl -n web describe zones.firewall.unifi.kbridge.io lab
```

## Before you start

A mistake in a network or in a policy cuts traffic, possibly the traffic between kbridge and the gateway.

- Never manage the network that carries the cluster, nor the default network of the site. The `Network` kind refuses VLAN 1.
- Set `deletionPolicy: Orphan` on a `Network` that carries real traffic : deleting the resource then leaves the VLAN in place.
- Choose the [drift policy](#drift-policy) of each policy in advance, not during an incident.
- Try a new graph on a VLAN that nothing uses.

## Policies that UniFi adds with a zone

UniFi creates its own policies when a zone appears. Each new zone comes with `SYSTEM_DEFINED` policies, such as `Block All Traffic`, `Allow Return Traffic` and `Block Invalid Traffic`, one set for each pair of zones. kbridge neither creates nor manages them, and they disappear when the zone is deleted.

Delete a graph in reverse order : policies, then networks, then zones, then lists. UniFi refuses to delete a network that a policy uses.

## Names instead of identifiers

UniFi links objects by identifiers that it assigns. The specs hold names instead : a network names its zone, a policy names its zones, networks and lists. At each sync kbridge reads the lists of the site and translates the names, in both directions.

- A name that the gateway does not hold fails the sync with `no such key: <name>`, before any write.
- Two objects of the same kind with the same name make the name ambiguous, and the sync fails. Keep names unique.
- A renamed zone, network or list shows as drift on the resources that name it.
- kbridge reads up to 200 objects of each kind.

System zones, such as `Internal` and `External`, and networks created in the UniFi interface are named the same way, without a kbridge resource.

## Settings kbridge does not manage

UniFi replaces a whole object on update. kbridge therefore reads the object first and sends it back with the fields of the spec on top : the IPv6 settings of a network, its other DHCP options, or the schedule of a policy stay as they are.

A field left out of the spec is not managed : kbridge neither sets it nor reports a change made to it elsewhere. That includes `enabled` : a policy that someone disables on the gateway is not drift unless the spec says `enabled: true`. The `source` and `destination` of a policy are the exception : kbridge owns each of them as a whole, so a filter added in the UniFi interface counts as drift.

## Network fields

Only networks that the gateway routes are managed.

| Field | Required | Description |
|---|---|---|
| `name` | yes | Name of the network. |
| `vlanId` | yes | 2 to 4009. |
| `hostIpAddress` | yes | IPv4 address of the gateway on the network, such as `10.99.0.1`. |
| `prefixLength` | yes | 8 to 30. |
| `zone` | no | Name of the firewall zone. Without it, the network stays in the zone UniFi gave it. |
| `enabled` | no | kbridge creates a network enabled. |
| `internetAccessEnabled` | no | Created `true`. |
| `isolationEnabled` | no | Created `false`. |
| `cellularBackupEnabled` | no | Created `true`. |
| `mdnsForwardingEnabled` | no | |
| `autoScaleEnabled` | no | Lets UniFi grow the subnet. Created `false`. |
| `dhcp.mode` | with `dhcp` | `SERVER`, `RELAY`, or `NONE` to remove the DHCP service. |
| `dhcp.ipAddressRange` | for `SERVER` | `start` and `stop` of the leased addresses. |
| `dhcp.leaseTimeSeconds` | no | Created 86400. |
| `dhcp.dnsServerIpAddressesOverride` | no | Up to four DNS servers given to clients. |
| `dhcp.domainName` | no | |
| `dhcp.pingConflictDetectionEnabled` | no | Created `true`. |
| `dhcp.dhcpServerIpAddresses` | for `RELAY` | Servers the gateway relays to. |

UniFi refuses to delete a network that something still uses.

## Zone fields

| Field | Required | Description |
|---|---|---|
| `name` | yes | Name of the zone. |
| `networks` | no | Names of the networks of the zone. Without it, the zone leaves its membership to the networks. |

A network belongs to one zone. Set the membership on one side only, either `zone` on the `Network` or `networks` on the `Zone` : with both, the two resources revert each other.

## Policy fields

| Field | Required | Description |
|---|---|---|
| `name` | yes | Name of the policy. UniFi accepts several policies with the same name. |
| `action` | yes | `ALLOW`, `BLOCK` or `REJECT`. |
| `allowReturnTraffic` | for `ALLOW` | Only for `ALLOW`. The gateway refuses `true` on a policy towards the `External` zone. |
| `ipVersion` | yes | `IPV4`, `IPV6` or `IPV4_AND_IPV6`. |
| `protocol` | no | `ALL`, `TCP`, `UDP`, `TCP_UDP`, `ICMP` (IPv4) or `ICMPV6` (IPv6). Without it, the policy keeps the protocol filter it has. |
| `enabled` | no | kbridge creates a policy enabled. |
| `loggingEnabled` | no | Created `false`. |
| `source`, `destination` | yes | The two ends, described below. |

Each end takes :

| Field | Required | Description |
|---|---|---|
| `zone` | yes | Name of the zone. |
| `networks` | no | Names of networks. |
| `addresses` | no | IP addresses, subnets in canonical form such as `10.99.0.0/24`, or IPv4 ranges such as `10.99.0.10-10.99.0.20`. |
| `addressList` | no | Name of a `TrafficMatchingList` of addresses. |
| `domains` | no | Lowercase domain names. |
| `ports` | no | Ports or ranges, as strings : `"443"`, `"8000-8100"`. |
| `portList` | no | Name of a `TrafficMatchingList` of ports. |

`networks`, `addresses`, `addressList` and `domains` exclude one another, as do `ports` and `portList`. An end with only `zone` matches the whole zone.

Not managed :

- The order of the policies. UniFi places a new policy after the existing ones of the same pair of zones.
- Filters on MAC addresses, regions, applications and VPNs, and filters that match the opposite of their value. Such a filter reads as `unsupported` or as its plain value, so do not adopt a policy that uses one.
- Schedules and connection states, which kbridge sends back unchanged.

## TrafficMatchingList fields

| Field | Required | Mutable | Description |
|---|---|---|---|
| `name` | yes | yes | Name of the list. |
| `type` | yes | no | `IPV4_ADDRESSES`, `IPV6_ADDRESSES` or `PORTS`. |
| `items` | yes | yes | Addresses, subnets and IPv4 ranges, or ports and port ranges, written as in a policy. |

## Rule fields

An ACL rule filters traffic on the switches, where a firewall policy filters it on the gateway. It needs switches that support ACLs.

| Field | Required | Mutable | Description |
|---|---|---|---|
| `name` | yes | yes | Name of the rule. |
| `type` | yes | no | `IPV4` or `MAC`. |
| `action` | yes | yes | `ALLOW` or `BLOCK`. |
| `enabled` | no | yes | kbridge creates a rule enabled. |
| `description` | no | yes | |
| `protocol` | no | yes | Only for `IPV4`: `ALL`, `TCP`, `UDP` or `TCP_UDP`. Without it, the rule keeps the protocol filter it has. |
| `network` | for `MAC` | yes | Only for `MAC`: name of the network the rule applies to. |
| `source`, `destination` | no | yes | The two ends, described below. Without the field, the rule keeps the filter it has; an empty one, `{}`, removes the filter. |

Each end of an `IPV4` rule takes :

| Field | Description |
|---|---|
| `networks` | Names of networks. |
| `addresses` | IPv4 addresses, or subnets in canonical form such as `10.99.0.0/24`. |
| `ports` | Port numbers, from 1 to 65535. |

`networks` and `addresses` exclude each other. `ports` alone matches the ports of any address. UniFi refuses ports on a rule without a protocol filter : set `protocol` to `TCP`, `UDP` or `TCP_UDP` with them.

Each end of a `MAC` rule takes :

| Field | Description |
|---|---|
| `macAddresses` | MAC addresses in lowercase with colons, such as `00:11:22:33:44:55`. |
| `prefixLength` | 1 to 48 : the leading bits that must match. Without it, the whole address must match. |

Not managed :

- The order of the rules. UniFi places a new rule after the existing ones.
- The switches that enforce the rule. kbridge creates a rule that every switch of the site enforces, and sends back unchanged a selection made in the UniFi interface.

## Drift policy

Each resource chooses one of two drift policies with `spec.driftPolicy` :

| Policy | Behaviour | Use it when |
|---|---|---|
| `Reapply`, the default | kbridge reverts a change made in the UniFi interface at the next sync. | Git is the only source of truth. |
| `Alert` | kbridge reports the change with `Synced=False` and a `DriftDetected` event, and leaves it in place. | An operator must be able to change a rule on the gateway during an incident. |

Under `Alert`, the change stays until someone copies it to the spec or reverts it on the gateway. See [Drift](operating.md#drift).

## Identifiers

UniFi assigns the identifier of each object, and kbridge stores it in the `kbridge.io/external-name` annotation, as for [DNS records](unifi-dns.md#identifiers): set the annotation to manage an object created elsewhere, and expect `CreatePending` after an interrupted create.

## Examples

These files are in [`docs/examples`](examples/).

### `unifi-network.yaml`

A VLAN with a DHCP server, kept on the gateway when the resource is deleted.

```yaml
# Orphan keeps the VLAN on the gateway when this resource is deleted, so that a mistake in Kubernetes cannot cut a network.
apiVersion: network.unifi.kbridge.io/v1alpha1
kind: Network
metadata:
  name: lab
  namespace: web
spec:
  providerConfigRef: unifi-home
  deletionPolicy: Orphan
  forProvider:
    name: Lab
    vlanId: 99
    zone: Lab
    hostIpAddress: 10.99.0.1
    prefixLength: 24
    isolationEnabled: true
    dhcp:
      mode: SERVER
      ipAddressRange:
        start: 10.99.0.100
        stop: 10.99.0.254
```

### `unifi-firewall-zone.yaml`

A zone whose networks name it.

```yaml
# This zone leaves its membership to the networks, which name their zone.
apiVersion: firewall.unifi.kbridge.io/v1alpha1
kind: Zone
metadata:
  name: lab
  namespace: web
spec:
  providerConfigRef: unifi-home
  forProvider:
    name: Lab
```

### `unifi-firewall-policy.yaml`

A block policy between two zones, under `Alert`.

```yaml
# Under Alert, kbridge reports a change made in the UniFi interface and leaves it in place, so that an urgent fix survives.
apiVersion: firewall.unifi.kbridge.io/v1alpha1
kind: Policy
metadata:
  name: lab-to-internal
  namespace: web
spec:
  providerConfigRef: unifi-home
  driftPolicy: Alert
  forProvider:
    name: Block Lab to Internal
    action: BLOCK
    ipVersion: IPV4
    protocol: ALL
    loggingEnabled: true
    source:
      zone: Lab
    destination:
      zone: Internal
```

### `unifi-traffic-matching-list.yaml`

A list of addresses for policies.

```yaml
# Firewall policies name this list of addresses, so that a changed subnet is edited in one place.
apiVersion: firewall.unifi.kbridge.io/v1alpha1
kind: TrafficMatchingList
metadata:
  name: lab-servers
  namespace: web
spec:
  providerConfigRef: unifi-home
  forProvider:
    name: Lab servers
    type: IPV4_ADDRESSES
    items:
      - 10.99.0.0/24
      - 10.99.1.10-10.99.1.20
```

### `unifi-acl-rule.yaml`

An ACL rule that blocks one network from another on the switches.

```yaml
# The switches drop what the network named Lab sends to the one named Printers.
apiVersion: acl.unifi.kbridge.io/v1alpha1
kind: Rule
metadata:
  name: lab-to-printers
  namespace: web
spec:
  providerConfigRef: unifi-home
  forProvider:
    name: Block Lab to Printers
    type: IPV4
    action: BLOCK
    protocol: ALL
    source:
      networks: [Lab]
    destination:
      networks: [Printers]
```

### With kro

- [`kro/lab-network-rgd.yaml`](examples/kro/lab-network-rgd.yaml) and [`kro/lab-network.yaml`](examples/kro/lab-network.yaml): A `LabNetwork` type that builds a zone, a network and two policies.
- [`kro/home-network-rgd.yaml`](examples/kro/home-network-rgd.yaml) and [`kro/home-network.yaml`](examples/kro/home-network.yaml): A `HomeNetwork` type that builds several VLANs, each in its zone, and the policies between them.

## A VLAN for connected devices

Cameras, plugs and speakers rarely get updates, so they go on a network that cannot reach the rest of the house. [`examples/unifi-iot`](examples/unifi-iot/) holds the four resources of such a network :

| File | Holds |
|---|---|
| [`zone.yaml`](examples/unifi-iot/zone.yaml) | The `IoT` zone. |
| [`network.yaml`](examples/unifi-iot/network.yaml) | VLAN 30 in that zone, with a DHCP server. |
| [`to-home-assistant.yaml`](examples/unifi-iot/to-home-assistant.yaml) | The devices reach Home Assistant and its MQTT broker. |
| [`from-home.yaml`](examples/unifi-iot/from-home.yaml) | The main network opens connections to the devices. |

UniFi [blocks the traffic between two zones](#policies-that-unifi-adds-with-a-zone) until a policy allows it. The devices therefore reach only what the two policies open : no policy leads to the internet, and the rest of the main network stays closed to them.

Set the address of Home Assistant and the name of your main zone, then apply the files :

```bash
kubectl apply -f docs/examples/unifi-iot/zone.yaml
kubectl apply -f docs/examples/unifi-iot/network.yaml
kubectl apply -f docs/examples/unifi-iot/to-home-assistant.yaml -f docs/examples/unifi-iot/from-home.yaml
kubectl -n web get zones.firewall.unifi.kbridge.io,networks.network.unifi.kbridge.io,policies.firewall.unifi.kbridge.io
```

The network names its zone and the policies name both zones. A resource applied before the object it names fails its first sync and succeeds at a later one.

A device that needs a cloud service gets a policy from `IoT` to `External`, like the one of the [`HomeNetwork` type](#a-whole-network-with-kro).

## A lab network with kro

The `LabNetwork` example builds an isolated VLAN from five values :

1. A `Zone` named after the instance.
2. A `Network` in that zone, with a DHCP server.
3. A `Policy` that allows the network to reach the internet, under `Reapply`.
4. A `Policy` that blocks it from the `Internal` zone, under `Alert`.

Each resource names the previous one through `status.atProvider`, so kro creates them in order and deletes them in reverse.

```bash
kubectl apply -f docs/examples/kro/rbac.yaml
kubectl apply -f docs/examples/kro/lab-network-rgd.yaml
kubectl apply -f docs/examples/kro/lab-network.yaml
```

## A whole network with kro

The `HomeNetwork` example builds every VLAN of a site from one resource, with the firewall policies that cross two VLANs :

```yaml
spec:
  networks:
    - name: Servers
      vlanId: 10
      gateway: 10.10.0.1
      dhcpStart: 10.10.0.100
      dhcpStop: 10.10.0.254
    - name: IoT
      vlanId: 20
      gateway: 10.20.0.1
      dhcpStart: 10.20.0.100
      dhcpStop: 10.20.0.254
      internet: false
  rules:
    - name: Allow IoT to the MQTT broker
      from: IoT
      to: Servers
      ports: ["1883", "8883"]
```

For each entry of `networks`, the graph creates :

1. A `Zone` with the name of the network.
2. A `Network` in that zone, a /24 with a DHCP server.
3. A `Policy` that allows the zone to reach the internet, unless `internet` is `false`.

For each entry of `rules`, it creates an `ALLOW` policy from the zone `from` to the ports of the zone `to`, with return traffic.

Each network has its own zone, and UniFi [blocks the traffic between two zones](#policies-that-unifi-adds-with-a-zone) until a policy allows it. The VLANs are therefore closed to each other, and `rules` lists what crosses. `from` and `to` also take a zone that the graph does not manage, such as `Internal`, the zone of the default network.

```bash
kubectl apply -f docs/examples/kro/rbac.yaml
kubectl apply -f docs/examples/kro/home-network-rgd.yaml
kubectl apply -f docs/examples/kro/home-network.yaml
kubectl -n web get zones.firewall.unifi.kbridge.io,networks.network.unifi.kbridge.io,policies.firewall.unifi.kbridge.io
```

The zones come first, then the networks once every zone is ready, then the policies once every network is ready.

| Field | Default | Description |
|---|---|---|
| `providerConfig` | `unifi-home` | `ProviderConfig` of the gateway. |
| `networks[].name` | required | Name of the zone and of the network. |
| `networks[].vlanId` | required | 2 to 4009. |
| `networks[].gateway` | required | Address of the gateway on the network, which is its /24. |
| `networks[].dhcpStart`, `dhcpStop` | required | Range of the leased addresses. |
| `networks[].internet` | `true` | Whether the network reaches the internet. |
| `rules[].name` | required | Name of the policy on the gateway. |
| `rules[].from`, `to` | required | Zones of the source and of the destination. |
| `rules[].protocol` | `TCP` | `TCP`, `UDP` or `TCP_UDP`. |
| `rules[].ports` | required | Ports or ranges of the destination, as strings. |

Removing a network from the list deletes its policies, its VLAN and its zone on the gateway. Read [Before you start](#before-you-start) first, and remove the rules that name a network before the network itself.
