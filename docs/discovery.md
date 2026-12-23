# Discovering existing objects

A provider account often holds objects long before kbridge is installed: guests of a Proxmox VE cluster, records of a DNS zone, buckets. Discovery lists them and creates one managed resource for each object that has none, so that you do not write them by hand.

Discovery only reads the provider API. It never creates, changes or deletes an external object. The resources it creates then follow their own policies, and the defaults keep the objects as they are:

- `driftPolicy: Alert`: kbridge reports a difference, and does not revert it;
- `deletionPolicy: Orphan`: deleting the resource leaves the object in place.

## Turn it on

Set `spec.discovery` in the `ProviderConfig`:

```yaml
apiVersion: kbridge.io/v1alpha1
kind: ProviderConfig
metadata:
  name: proxmox-lab
spec:
  provider: proxmox
  allowedNamespaces: [infra]
  endpoint: https://pve.example.internal:8006/api2/json
  credentials:
    source: Secret
    secretRef:
      name: proxmox-token
  discovery:
    mode: Continuous
    namespace: infra
    resources: [virtual-machine]
    interval: 10m
```

| Field | Required | Default | Description |
|---|---|---|---|
| `mode` | yes | | `Once` or `Continuous`. See [Modes](#modes). |
| `namespace` | yes | | Namespace of the resources that discovery creates. It must exist, and be one of `allowedNamespaces`. |
| `resources` | no | all | Resource names of the provider, such as `virtual-machine`. An unknown name stops the pass. |
| `interval` | no | `10m` | Time between two passes in `Continuous` mode, at least `1m`. |
| `driftPolicy` | no | `Alert` | Drift policy of the resources created: `Reapply`, `Alert` or `Ignore`. |
| `deletionPolicy` | no | `Orphan` | Deletion policy of the resources created: `Orphan` or `Delete`. |

The two policies apply when a resource is created. Changing them later does not touch the resources that exist.

## Modes

The controller runs discovery in its own namespace, as a workload named `kbridge-discover-<ProviderConfig>`, with its own image, service account and descriptors.

| Mode | Workload | Behaviour |
|---|---|---|
| `Once` | `Job` | Runs one pass when the `ProviderConfig` appears, and again when its discovery settings or the kbridge image change. |
| `Continuous` | `Deployment`, one replica | Runs a pass at every `interval`, so that an object created in the provider gets its resource. |

Changing the mode replaces the workload. Removing `spec.discovery`, or the `ProviderConfig`, deletes it; the resources already created stay.

The controller checks the workloads every 10 minutes. A `Job` deleted by hand therefore comes back and runs again, which does no harm: a pass skips the objects that have a resource.

```bash
kubectl -n kbridge logs job/kbridge-discover-proxmox-lab
kubectl get virtualmachines.compute.proxmox.kbridge.io -A -l kbridge.io/discovered-by=proxmox-lab
```

## What a pass does

1. It lists the external objects of each kind, and reads each one as the controller does.
2. It skips an object whose identifier is the `kbridge.io/external-name` of a resource of the same `ProviderConfig`, in any namespace.
3. It creates a resource for each other object, with that annotation and the label `kbridge.io/discovered-by`. The controller then [adopts](operating.md#adoption) the object.

Two cases need you:

- Two objects can give the same resource name. The first gets the resource; the log names the second, and you write its resource yourself.
- When you delete a discovered resource, its object still exists, so the next pass creates the resource again. To leave an object out for good, remove its kind from `resources`.

An object deleted in the provider keeps its resource, which reports the drift.

A pass that leaves an object out because of an error logs it, goes on with the others, and ends in failure. A `Job` then tries again, 3 times at most.

## Preview

`kbridge discover` prints the resources as YAML, without creating anything, and works from a workstation:

```bash
./bin/kbridge discover --descriptors providers --namespace kbridge --kubeconfig ~/.kube/config \
  --provider-config proxmox-lab --target-namespace infra > discovered.yaml
```

The file suits a GitOps repository: review it, commit it, and leave `spec.discovery` unset. `--apply` creates the resources instead, and `--apply --watch` does what `Continuous` mode does. The [README](../README.md#kbridge-discover) lists every flag.

## What each provider discovers

The credentials need the right to list the objects, in addition to what the resource itself needs.

| Resource | Left out | Additional access |
|---|---|---|
| `proxmox/virtual-machine` | Templates, LXC containers, and guests without a boot disk on `scsi0` or a network device on `net0`. `state` stays unset, so kbridge never starts or stops the guest. | None: `VM.Audit` shows the guests. |
| `proxmox/storage` | Types other than `dir` and `nfs`. | None. |
| `aws/s3-bucket` | Nothing, up to 10,000 buckets. | `s3:ListAllMyBuckets`. The listing goes to `us-east-1`, or to `spec.values.listRegion`. |
| `cloudflare/r2-bucket` | Jurisdictions other than the default one and `eu`; buckets after the first 1,000 of each. | None. |
| `cloudflare/dns-record` | Types other than `A`, `AAAA`, `CNAME`, `TXT`, `MX` and `NS`; zones after the first 50; records after the first 5,000 of a zone. | `Zone: Read`. Only the zones that the token sees are listed. |
| `unifi/dns-record` | Types other than `A`, `AAAA`, `CNAME`, `TXT` and `MX`. | None. |
| `unifi/network` | Networks that the gateway does not manage. Only the DHCP mode is taken over, not the other DHCP settings. | None. |
| `unifi/firewall-zone`, `unifi/traffic-matching-list` | Nothing more than the line below. | None. |
| `unifi/firewall-policy` | Policies with a protocol or a filter that the kind cannot express. | None. |
| Every `unifi` resource | Objects that UniFi defines itself; objects after the first 200. | None. |

`cloudflare/secrets-store-secret` has no discovery: the API never returns the value of a secret, and the resource must name the Kubernetes Secret that holds it.

Discovery of virtual machines and storages has listed a real Proxmox VE cluster. For AWS, Cloudflare and UniFi it passed scripted test cases only: preview the result before you turn it on.

To add discovery to a descriptor, see the [descriptor reference](descriptor-reference.md#discovery).
