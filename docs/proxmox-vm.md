# Proxmox VE virtual machines

The `proxmox/virtual-machine` descriptor manages QEMU guests of a Proxmox VE cluster as `VirtualMachine.compute.proxmox.kbridge.io` resources : it creates the guest from a cloud image or with an ISO, sets its CPU, memory, disk, network and cloud-init values, and starts or stops it as the spec says. It follows the API schema of Proxmox VE 9. It has run against a real Proxmox VE 9.2 node for a guest with an empty disk and an ISO : created, resized in memory, reverted after a change in the web interface, and deleted. Cloud images, cloud-init, starting a guest and the other fields follow the API schema and passed scripted test cases only.

## Setup

These five steps go from the chart to a first virtual machine. Paste each block after you replace the example values with yours.

### 1. Install the provider

The chart installs the CRDs and the controllers of the providers that `providers` lists. On a release that already runs, name every provider you use : the value replaces the list.

```bash
helm upgrade --install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.8.0 \
  --namespace kbridge --create-namespace --set 'providers={proxmox}'
```

[Installing with Helm](helm.md) has the other values.

### 2. Store the credentials

The Secret holds the whole `Authorization` header, and the token secret in it is the one that `pveum user token add` prints, as [Creating the API token](#creating-the-api-token) shows.

```bash
# The Secret holds the whole Authorization header, which kbridge sends as it is.
read -rs PVE_SECRET
printf 'PVEAPIToken=kbridge@pve!kbridge=%s' "$PVE_SECRET" | kubectl -n kbridge create secret generic proxmox-token --from-file=value=/dev/stdin
unset PVE_SECRET
```

### 3. Create the ProviderConfig

`spec.endpoint` is the address of any node followed by `/api2/json`. Save this file, set its values, then apply it with `kubectl apply -f`:

```yaml
# The endpoint is the address of any node of the cluster, followed by /api2/json.
# The Secret kbridge/proxmox-token (key value) holds the whole Authorization header: PVEAPIToken=kbridge@pve!kbridge=<secret>.
apiVersion: kbridge.io/v1alpha1
kind: ProviderConfig
metadata:
  name: proxmox-lab
spec:
  provider: proxmox
  allowedNamespaces: [web]
  endpoint: https://pve.example.internal:8006/api2/json
  credentials:
    source: Secret
    secretRef:
      name: proxmox-token
```

### 4. Create a first virtual machine

The namespace must be one that the `ProviderConfig` allows.

```bash
kubectl create namespace web
```

Save this manifest as `proxmox-vm.yaml`, with your own values :

```yaml
# This virtual machine boots an Ubuntu cloud image with a static address, ready to join a Kubernetes cluster.
apiVersion: compute.proxmox.kbridge.io/v1alpha1
kind: VirtualMachine
metadata:
  name: k8s-cp-1
  namespace: web
spec:
  providerConfigRef: proxmox-lab
  forProvider:
    vmid: 201
    node: pve1
    name: k8s-cp-1
    cores: 4
    memory: 8192
    cpu: host
    storage: local-lvm
    diskSize: 40
    image: local:import/noble-server-cloudimg-amd64.qcow2
    bridge: vmbr0
    vlan: 2
    ciUser: ops
    sshKeys:
      - ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleKeyOnlyReplaceWithYourOwnPublicKey00 ops@laptop
    ipConfig:
      address: 192.168.2.11/24
      gateway: 192.168.2.1
    nameserver: 192.168.2.1
    searchDomain: home.arpa
    agent: true
    onboot: true
    tags: [k8s, control-plane]
    state: running
```

```bash
kubectl apply -f proxmox-vm.yaml
```

### 5. Check the result

```bash
kubectl -n web get virtualmachines.compute.proxmox.kbridge.io
```

```text
NAME       READY   SYNCED   EXTERNAL-NAME   AGE
k8s-cp-1   True    True     201             30s
```

`SYNCED` says that the last sync succeeded, and `READY` that the object exists. When one stays `False`, the reason is in the conditions, which [Status](operating.md#status) lists :

```bash
kubectl -n web describe virtualmachines.compute.proxmox.kbridge.io k8s-cp-1
```

## Prerequisites

- Proxmox VE 9.
- The address of any node, which goes in `spec.endpoint` of the `ProviderConfig`, followed by `/api2/json`.
- A decision on the certificate, as [Self-hosted APIs](operating.md#self-hosted-apis) explains : a new cluster has a self-signed one, which kbridge refuses.
- A storage for guest disks, such as `local-lvm`.
- For a cloud image, a storage that accepts the `import` content, and the image on it. The web interface downloads one under *Storage > Import > Download from URL*.
- For a clone, a template on the same node, without a cloud-init drive.
- An API token with the privileges that [Creating the API token](#creating-the-api-token) lists.

## Creating the API token

Create a dedicated user and its token on a node. The role lets kbridge create, configure, start, stop and destroy guests, allocate their disks and attach them to a bridge :

```bash
pveum user add kbridge@pve --comment "kbridge controller"
pveum role add KbridgeGuests --privs "VM.Allocate,VM.Audit,VM.Clone,VM.PowerMgmt,VM.Config.CDROM,VM.Config.CPU,VM.Config.Cloudinit,VM.Config.Disk,VM.Config.HWType,VM.Config.Memory,VM.Config.Network,VM.Config.Options,Datastore.AllocateSpace,Datastore.Audit,SDN.Use"
pveum acl modify /vms --users kbridge@pve --roles KbridgeGuests
pveum acl modify /storage --users kbridge@pve --roles KbridgeGuests
pveum acl modify /sdn/zones/localnetwork --users kbridge@pve --roles KbridgeGuests
pveum user token add kbridge@pve kbridge --privsep 0
```

`VM.Audit` lets kbridge see the guests : without it every guest looks absent and creates fail. Store the token secret that the last command prints in the Secret of [Setup](#setup).

## Existing guests

kbridge can create the resources of the guests that the cluster already runs, without starting, stopping or changing them : see [Discovering existing objects](discovery.md).

## Guest fields

| Field | Required | Mutable | Description |
|---|---|---|---|
| `vmid` | yes | no | Guest ID, 100 or more, unique in the cluster. It is the external name of the resource. |
| `node` | yes | no | Node that runs the guest. |
| `name` | no | yes | DNS name shown by Proxmox VE and given to the guest by cloud-init. |
| `cores`, `sockets` | no | yes | Cores per socket and sockets. |
| `memory` | no | yes | Memory in MiB. |
| `cpu` | no | yes | Emulated CPU type, such as `host` or `x86-64-v2-AES`. |
| `storage` | yes | no | Storage of the boot disk and of the cloud-init drive. |
| `diskSize` | yes | grows only | Size of the boot disk in GiB. |
| `image` | no | no | Volume the boot disk starts as a copy of, such as `local:import/noble-server-cloudimg-amd64.qcow2`. Without it the disk is empty. |
| `iso` | no | yes | ISO volume in a CD drive, such as `local:iso/debian-13.iso`, which the guest boots from while its disk is empty. |
| `clone` | no | no | Guest ID of a template the guest starts as a full copy of. It keeps the devices of the template, gets a cloud-init drive on `ide2`, and excludes `image` and `iso`. |
| `bridge` | yes | yes | Bridge of the network device, such as `vmbr0`. |
| `vlan` | no | yes | VLAN tag of the network device, 1 to 4094. |
| `ciUser` | no | yes | User that cloud-init configures. |
| `ciPasswordSecretRef` | no | yes | `{name, key}` of a Kubernetes Secret that holds the password of that user. See [Write-only values](descriptor-reference.md#write-only-values). |
| `sshKeys` | no | yes | Public SSH keys of that user, one per item. |
| `ipConfig` | no | yes | `address`, either `dhcp` or an IPv4 address with its prefix length, and `gateway` for a static address. |
| `nameserver`, `searchDomain` | no | yes | DNS servers, separated by a space, and search domain that cloud-init sets. |
| `agent` | no | yes | Whether Proxmox VE talks to the QEMU guest agent. |
| `onboot` | no | yes | Whether the guest starts with its node. |
| `tags` | no | yes | Lowercase tags. |
| `state` | no | yes | `running` or `stopped`. kbridge creates a guest stopped unless the spec says `running`. |

A field left out is not managed : kbridge neither sets it nor reports a change made to it elsewhere.

`status.atProvider` also gives `macAddress`, the MAC address Proxmox VE assigned to the network device, for a DHCP reservation or a DNS record.

A guest created without `clone` gets a VirtIO SCSI controller, one VirtIO network device, a serial console, the Linux guest type and a cloud-init drive. Not managed : more disks or network devices, IPv6 cloud-init addresses, UEFI, PCI passthrough, linked clones, templates, snapshots, migration and LXC containers.

## Behaviour to know

- **Tasks.** Proxmox VE runs each guest operation as a task. kbridge waits for the task, up to 15 minutes, before the next call, and a failed task fails the sync with its exit status. See [Asynchronous work](descriptor-reference.md#asynchronous-work).
- **Disk.** A disk imported from an image or copied from a template has the size of its source, so kbridge grows it to `diskSize` before the first boot, and a `diskSize` below that size fails. The API server refuses a smaller `diskSize` later.
- **Cloud-init.** Proxmox VE regenerates the cloud-init drive when the guest starts, so a changed value reaches the guest at its next start, and only if the image runs cloud-init.
- **CPU and memory.** Proxmox VE applies a change that the guest cannot take while it runs at its next stop and start.
- **Stopping.** `state: stopped` asks the guest to shut down, and powers it off after 2 minutes. Deleting the resource powers the guest off, then destroys it with its disks and removes it from backup and HA jobs. Use `deletionPolicy: Orphan` to keep a guest.
- **Node.** A guest migrated to another node reports `ImmutableDrift` on `node`, and kbridge leaves it alone.
- **Network device.** A changed `bridge` or `vlan` keeps the MAC address and the other options of the device.

## Identifiers

The external name is the `vmid`, so kbridge finds a guest again after an interrupted create. A resource whose `vmid` belongs to a guest created elsewhere does not take it over : see [Adoption](operating.md#adoption).

## Examples

These files are in [`docs/examples`](examples/), and the test suite validates each of them against the generated CRDs.

### `proxmox-vm.yaml`

A guest from an Ubuntu cloud image, with a static address, ready to join a Kubernetes cluster.

```yaml
# This virtual machine boots an Ubuntu cloud image with a static address, ready to join a Kubernetes cluster.
apiVersion: compute.proxmox.kbridge.io/v1alpha1
kind: VirtualMachine
metadata:
  name: k8s-cp-1
  namespace: web
spec:
  providerConfigRef: proxmox-lab
  forProvider:
    vmid: 201
    node: pve1
    name: k8s-cp-1
    cores: 4
    memory: 8192
    cpu: host
    storage: local-lvm
    diskSize: 40
    image: local:import/noble-server-cloudimg-amd64.qcow2
    bridge: vmbr0
    vlan: 2
    ciUser: ops
    sshKeys:
      - ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleKeyOnlyReplaceWithYourOwnPublicKey00 ops@laptop
    ipConfig:
      address: 192.168.2.11/24
      gateway: 192.168.2.1
    nameserver: 192.168.2.1
    searchDomain: home.arpa
    agent: true
    onboot: true
    tags: [k8s, control-plane]
    state: running
```

### With kro

- [`kro/cluster-node-rgd.yaml`](examples/kro/cluster-node-rgd.yaml): A `ClusterNode` type that creates such a guest from an ID, a node and an address, and publishes its MAC address.
