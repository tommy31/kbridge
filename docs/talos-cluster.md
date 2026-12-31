# Full Kubernetes cluster with a UniFi network and Talos

This example deploys a whole Kubernetes cluster from one `TalosCluster` resource :

- a UniFi zone and a VLAN with its DHCP server;
- two firewall policies, one towards the internet and one from the `Internal` zone to the Kubernetes and Talos APIs;
- Proxmox VE guests cloned from a Talos template;
- a Job that configures Talos, bootstraps etcd and stores the access to the cluster in Secrets.

kro orders these steps and kbridge talks to UniFi and Proxmox VE. It ran end to end on a UDM Pro (Network 11.1.61) and Proxmox VE 9 with Talos v1.14.3 : one control plane reached `Ready` with Kubernetes v1.37.0, with OrbStack on a workstation as the management cluster.

## Files

| File | Role |
|---|---|
| [`talos-cluster-rgd.yaml`](examples/talos-cluster/talos-cluster-rgd.yaml) | The `TalosCluster` kind and its graph of resources. |
| [`talos-cluster.yaml`](examples/talos-cluster/talos-cluster.yaml) | One cluster : a namespace and a `TalosCluster`. |
| [`rbac.yaml`](examples/talos-cluster/rbac.yaml) | What kro may create, and the Secrets the Job may write. |
| [`bootstrap/bootstrap.sh`](examples/talos-cluster/bootstrap/bootstrap.sh) | The script of the Job : configuration, bootstrap and Secrets. |
| [`bootstrap/Dockerfile`](examples/talos-cluster/bootstrap/Dockerfile) | The image of the Job, with `talosctl` and `kubectl`. |

## Prerequisites

- kbridge with the `unifi/firewall-zone`, `unifi/network`, `unifi/firewall-policy` and `proxmox/virtual-machine` resources, and the ProviderConfigs `unifi-home` and `proxmox-lab`, whose `allowedNamespaces` include the namespace of the cluster. See [UniFi networks and firewall](unifi-network.md) and [Proxmox VE virtual machines](proxmox-vm.md).
- kro v0.10 or later.
- A Talos template on the Proxmox VE node, built from a `nocloud` image of the [Talos Image Factory](https://factory.talos.dev/), without a cloud-init drive : kbridge adds one to each clone.
- A management cluster that reaches the cluster network on ports 50000 (Talos API) and 6443 (Kubernetes API). The `management` policy opens them from the `Internal` zone.

## Usage

Build the image of the Job where the management cluster can pull it. The RGD names it `kbridge-talos-bootstrap:v1.14.1` with `imagePullPolicy: Never`, which suits a local cluster such as OrbStack; push it to a registry for any other cluster.

```bash
docker build -t kbridge-talos-bootstrap:v1.14.1 docs/examples/talos-cluster/bootstrap
```

Install the permissions and the kind, then create the cluster :

```bash
kubectl apply -f docs/examples/talos-cluster/rbac.yaml
kubectl apply -f docs/examples/talos-cluster/talos-cluster-rgd.yaml
kubectl apply -f docs/examples/talos-cluster/talos-cluster.yaml
kubectl -n talos-lab get talosclusters.kro.run lab -w
```

The instance turns `ACTIVE` once the Job has seen every node `Ready`. The kubeconfig of the new cluster is then in the Secret `talos-lab-kubeconfig`:

```bash
kubectl -n talos-lab get secret talos-lab-kubeconfig -o jsonpath='{.data.kubeconfig}' | base64 -d > talos-lab.kubeconfig
kubectl --kubeconfig talos-lab.kubeconfig get nodes
```

## Parameters

| Field | Default | Meaning |
|---|---|---|
| `name` | required | Name of the zone, of the network and of the cluster. |
| `vlanId` | required | VLAN of the cluster network. |
| `gateway` | required | Address of the gateway on the network, whose /24 is the cluster network. |
| `dhcpStart`, `dhcpStop` | required | DHCP range, outside the node addresses. |
| `template` | required | Guest ID of the Talos template to clone. |
| `installerImage` | required | Talos installer image, used for upgrades. |
| `controlPlanes` | required | `vmid` and `ip` of each control plane. |
| `workers` | `[]` | `vmid` and `ip` of each worker. Without workers, the control planes run the workloads. |
| `serviceSubnet` | `10.112.0.0/12` | Kubernetes service subnet. It must not contain the cluster network, or Talos leaves the node addresses out of its API certificate. |
| `power` | `running` | Power state of every guest. The Job only runs on running guests. |
| `proxmoxNode`, `storage`, `bridge` | `pve`, `local-lvm`, `vmbr0` | Where the guests run and attach. |
| `diskSize` | `100` | Disk size in GiB, at least the size of the template disk. |
| `controlPlaneCores`, `controlPlaneMemory` | `2`, `2048` | Size of each control plane, memory in MiB. Talos needs 2 GiB on a control plane. |
| `workerCores`, `workerMemory` | `2`, `2048` | Size of each worker. |

## Behaviour

- **The network outlives the cluster.** It has `deletionPolicy: Orphan`, so deleting a `TalosCluster` keeps the VLAN for the devices on it.
- **The PKI lives in the Secret `<name>-talos-secrets`.** The Job creates it once and reuses it, because a new PKI would lock it out of nodes that already run. Deleting the `TalosCluster` deletes it with the other Secrets.
- **The Job is not reconciled.** It runs once per creation. A change to the machine configuration needs a new Job : delete it and kro creates it again.
- **The Job can start before the guests are ready.** It waits for the Talos API of each node, up to 15 minutes.
- **The Secrets the child cluster needs**, such as the credentials of a CSI driver, are not created : kro only writes to the management cluster.
