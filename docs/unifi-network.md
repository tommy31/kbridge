# UniFi networks and firewall

Four descriptors manage the network layer of a UniFi gateway, such as a UDM Pro, through the official UniFi Network API:

| Descriptor | Kind | Manages |
|---|---|---|
| `unifi/network` | `Network.network.unifi.kbridge.io` | A VLAN that the gateway routes, with its DHCP service. |
| `unifi/firewall-zone` | `Zone.firewall.unifi.kbridge.io` | A firewall zone. |
| `unifi/firewall-policy` | `Policy.firewall.unifi.kbridge.io` | A firewall policy from one zone to another. |
| `unifi/traffic-matching-list` | `TrafficMatchingList.firewall.unifi.kbridge.io` | A named list of addresses or ports, which policies use. |

The four descriptors have run against a real UDM Pro on Network 11.1.61: each object was created, updated, reverted after a change made through the API of the gateway, and deleted, in a VLAN that nothing used. A policy under `Alert` reported a change and left it in place. The IPv6 settings of a network, ranges of addresses with `autoScaleEnabled`, schedules, and the other fields that the descriptors do not set have not been exercised.

The gateway, the API key and the site ID are those of [UniFi DNS records](unifi-dns.md#prerequisites).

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


## Before you start

A mistake in a network or in a policy cuts traffic, possibly the traffic between kbridge and the gateway.

- Never manage the network that carries the cluster, nor the default network of the site. The `Network` kind refuses VLAN 1.
- Set `deletionPolicy: Orphan` on a `Network` that carries real traffic: deleting the resource then leaves the VLAN in place.
- Choose the [drift policy](#drift-policy) of each policy before an incident does.
- Try a new graph on a VLAN that nothing uses.

## Policies that UniFi adds with a zone

UniFi creates its own policies when a zone appears: creating a zone with one network added 23 `SYSTEM_DEFINED` policies, such as `Block All Traffic`, `Allow Return Traffic` and `Block Invalid Traffic`, one set for each pair of zones. kbridge neither creates nor manages them, and they disappear when the zone is deleted. Expect the policy count of the gateway to grow by that amount for each zone kbridge creates.

Delete a graph in reverse order: policies, then networks, then zones, then lists. UniFi refuses to delete a network that a policy uses.

## Names instead of identifiers

UniFi links objects by identifiers that it assigns. The specs hold names instead: a network names its zone, a policy names its zones, networks and lists. At each sync kbridge reads the lists of the site and translates the names, in both directions.

- A name that the gateway does not hold fails the sync with `no such key: <name>`, before any write.
- Two objects of the same kind with the same name make the name ambiguous, and the sync fails. Keep names unique.
- A renamed zone, network or list shows as drift on the resources that name it.
- kbridge reads up to 200 objects of each kind.

System zones, such as `Internal` and `External`, and networks created in the UniFi interface are named the same way, without a kbridge resource.

## Settings kbridge does not manage

UniFi replaces a whole object on update. kbridge therefore reads the object first and sends it back with the fields of the spec on top: the IPv6 settings of a network, its other DHCP options, or the schedule of a policy stay as they are.

A field left out of the spec is not managed: kbridge neither sets it nor reports a change made to it elsewhere. That includes `enabled`: a policy that someone disables on the gateway is not drift unless the spec says `enabled: true`. The `source` and `destination` of a policy are the exception: kbridge owns each of them as a whole, so a filter added in the UniFi interface counts as drift.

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

A network belongs to one zone. Set the membership on one side only, either `zone` on the `Network` or `networks` on the `Zone`: with both, the two resources revert each other.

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

Each end takes:

| Field | Required | Description |
|---|---|---|
| `zone` | yes | Name of the zone. |
| `networks` | no | Names of networks. |
| `addresses` | no | IP addresses, subnets in canonical form such as `10.99.0.0/24`, or IPv4 ranges such as `10.99.0.10-10.99.0.20`. |
| `addressList` | no | Name of a `TrafficMatchingList` of addresses. |
| `domains` | no | Lowercase domain names. |
| `ports` | no | Ports or ranges, as strings: `"443"`, `"8000-8100"`. |
| `portList` | no | Name of a `TrafficMatchingList` of ports. |

`networks`, `addresses`, `addressList` and `domains` exclude one another, as do `ports` and `portList`. An end with only `zone` matches the whole zone.

Not managed:

- The order of the policies. UniFi places a new policy after the existing ones of the same pair of zones.
- Filters on MAC addresses, regions, applications and VPNs, and filters that match the opposite of their value. Such a filter reads as `unsupported` or as its plain value, so do not adopt a policy that uses one.
- Schedules and connection states, which kbridge sends back unchanged.

## TrafficMatchingList fields

| Field | Required | Mutable | Description |
|---|---|---|---|
| `name` | yes | yes | Name of the list. |
| `type` | yes | no | `IPV4_ADDRESSES`, `IPV6_ADDRESSES` or `PORTS`. |
| `items` | yes | yes | Addresses, subnets and IPv4 ranges, or ports and port ranges, written as in a policy. |

## Drift policy

Both policies make sense for a firewall, and each resource chooses with `spec.driftPolicy`:

| Policy | Behaviour | Use it when |
|---|---|---|
| `Reapply`, the default | kbridge reverts a change made in the UniFi interface at the next sync. | Git is the only source of truth. |
| `Alert` | kbridge reports the change with `Synced=False` and a `DriftDetected` event, and leaves it in place. | An operator must be able to change a rule on the gateway during an incident. |

Under `Alert`, the change stays until someone copies it to the spec or reverts it on the gateway. See [Drift](operating.md#drift).

## Identifiers

UniFi assigns the identifier of each object, and kbridge stores it in the `kbridge.io/external-name` annotation, as for [DNS records](unifi-dns.md#identifiers): set the annotation to manage an object created elsewhere, and expect `CreatePending` after an interrupted create.

## Examples

| File | Use |
|---|---|
| [`unifi-network.yaml`](examples/unifi-network.yaml) | A VLAN with a DHCP server, kept on the gateway when the resource is deleted. |
| [`unifi-firewall-zone.yaml`](examples/unifi-firewall-zone.yaml) | A zone whose networks name it. |
| [`unifi-firewall-policy.yaml`](examples/unifi-firewall-policy.yaml) | A block policy between two zones, under `Alert`. |
| [`unifi-traffic-matching-list.yaml`](examples/unifi-traffic-matching-list.yaml) | A list of addresses for policies. |
| [`kro/lab-network-rgd.yaml`](examples/kro/lab-network-rgd.yaml) and [`kro/lab-network.yaml`](examples/kro/lab-network.yaml) | A `LabNetwork` type that builds a zone, a network and two policies. |

## A lab network with kro

The `LabNetwork` example builds an isolated VLAN from five values:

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

The test suite checks the templates of this example against the generated CRDs; the example has not run with kro against a gateway yet.
