# Discovering existing objects

A provider account often holds objects long before kbridge is installed : guests of a Proxmox VE cluster, records of a DNS zone, buckets. Discovery lists them and creates one managed resource for each object that has none, so that you do not write them by hand.

Discovery only reads the provider API. It never creates, changes or deletes an external object. The resources it creates then follow their own policies, and the defaults keep the objects as they are :

- `driftPolicy: Alert` : kbridge reports a difference, and does not revert it;
- `deletionPolicy: Orphan` : deleting the resource leaves the object in place.

![kbridge discover reads the provider account and creates a resource for each object that has none, with deletionPolicy Orphan and driftPolicy Alert.](images/discovery.png)

## Turn it on

Set `spec.discovery` in the `ProviderConfig` :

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
    exclude:
      - resource: virtual-machine
        externalNames: ["105"]
```

| Field | Required | Default | Description |
|---|---|---|---|
| `mode` | yes | | `Once` or `Continuous`. See [Modes](#modes). |
| `namespace` | yes | | Namespace of the resources that discovery creates. It must exist, and be one of `allowedNamespaces`. |
| `resources` | no | all | Resource names of the provider, such as `virtual-machine`. An unknown name stops the pass. |
| `interval` | no | `10m` | Time between two passes in `Continuous` mode, at least `1m`. |
| `driftPolicy` | no | `Alert` | Drift policy of the resources created : `Reapply`, `Alert` or `Ignore`. |
| `deletionPolicy` | no | `Orphan` | Deletion policy of the resources created : `Orphan` or `Delete`. |
| `exclude` | no | none | Objects that discovery leaves without a resource : a `resource` name and the `externalNames` of its objects. See [Leave an object out](#leave-an-object-out). |

The two policies apply when a resource is created. Changing them later does not touch the resources that exist.

## Modes

The controller runs discovery in its own namespace, as a workload named `kbridge-discover-<ProviderConfig>`. The pod copies the controller container : image, service account, environment, mounted volumes, security and scheduling settings.

| Mode | Workload | Behaviour |
|---|---|---|
| `Once` | `Job` | Runs one pass when the `ProviderConfig` appears, and again when its discovery settings change. An upgrade of kbridge does not run it again. |
| `Continuous` | `Deployment`, one replica | Runs a pass at every `interval`, so that an object created in the provider gets its resource. |

A discovery workload is a process of its own, with its own rate limit budget for the `ProviderConfig`, so a pass runs alongside the controller and the two budgets add up toward the provider. See [Operating kbridge](operating.md#sync-cycle).

Changing the mode replaces the workload. Removing `spec.discovery`, or the `ProviderConfig`, deletes it; the resources already created stay.

The controller checks the workloads every 10 minutes. A `Job` deleted by hand therefore comes back and runs again : delete it to ask for a new pass. A pass skips the objects that have a resource, and creates again a resource that you deleted, unless you [left its object out](#leave-an-object-out).

## Status

Each pass that creates resources records how it ended in the `Discovered` condition of the `ProviderConfig` :

```bash
kubectl get providerconfigs
kubectl get providerconfig proxmox-lab -o jsonpath='{.status.conditions[?(@.type=="Discovered")]}'
```

| Status | Reason | Meaning |
|---|---|---|
| `True` | `Complete` | Every object has a resource or is left out. The message counts them. |
| `False` | `Incomplete` | Some objects have no resource. The message counts them and gives the first error; the logs give each one. |
| `False` | `Failed` | The pass could not run, for example for an unknown name in `resources`. |
| `False` | `WorkloadUnavailable` | The controller cannot run the workload. It needs `POD_NAME` and the right to read its own pod, which `deploy/controller.yaml` and `kbridge gen` give. |

The condition says nothing about a pod that never starts : check the workload too.

```bash
kubectl -n kbridge logs job/kbridge-discover-proxmox-lab
kubectl get virtualmachines.compute.proxmox.kbridge.io -A -l kbridge.io/discovered-by=proxmox-lab
```

## What a pass does

1. It lists the external objects of each kind.
2. It skips an object whose identifier is the `kbridge.io/external-name` of a resource of the same `ProviderConfig`, in any namespace, and an object that `exclude` names.
3. It reads each other object as the controller does, and creates its resource, with that annotation and the label `kbridge.io/discovered-by`. The controller then [adopts](operating.md#adoption) the object.

Only the objects without a resource are read. Once every object has one, a pass costs the listing calls alone.

Two cases need you :

- Two objects can give the same resource name. The first gets the resource; the log names the second. Write its resource yourself under another name, or leave the object out.
- A resource whose create was [interrupted](operating.md#interrupted-creates) may be any object without a resource, when the provider assigns the identifiers. The objects of that kind then wait, and the error names the resource. Settle it as that section says; the next pass takes the objects over.

## Take over a later change

With the default `Alert`, kbridge does not write an external change into the spec : an object changed in the provider after its discovery leaves the resource with `Synced=False`, reason `Drifted`, and `status.atProvider` holds the current values. To accept the change, either edit the spec to match, or let discovery write it again :

1. Check that the resource still has `deletionPolicy: Orphan`. With `Delete`, the next step deletes the external object.
2. Delete the resource.
3. In `Continuous` mode, the next pass creates it again with the current values. In `Once` mode, delete the `Job` to ask for a pass.

A resource that comes from Git is different : change it there.

## Leave an object out

When you delete a discovered resource, its object still exists, so the next pass creates the resource again. To leave the object out for good, read its identifier before you delete the resource, and add it to `exclude` :

```bash
kubectl -n infra get virtualmachines.compute.proxmox.kbridge.io legacy-105 \
  -o jsonpath='{.metadata.annotations.kbridge\.io/external-name}'
```

```yaml
  discovery:
    exclude:
      - resource: virtual-machine
        externalNames: ["105"]
```

An excluded object is neither read nor taken over. A resource that already manages it stays as it is.

An object deleted in the provider keeps its resource, which reports the drift.

A pass that leaves an object out because of an error logs it, goes on with the others, and ends in failure. A `Job` then tries again, 3 times at most.

## Preview

`kbridge discover` prints the resources as YAML, without creating anything, and works from a workstation :

```bash
./bin/kbridge discover --descriptors providers --namespace kbridge --kubeconfig ~/.kube/config \
  --provider-config proxmox-lab --target-namespace infra > discovered.yaml
```

The file suits a GitOps repository : review it, commit it, and leave `spec.discovery` unset. `--apply` creates the resources instead, and `--apply --watch` does what `Continuous` mode does. [Commands](commands.md#kbridge-discover) lists every flag.

## What each provider discovers

The credentials need the right to list the objects, in addition to what the resource itself needs.

| Resource | Left out | Additional access |
|---|---|---|
| `proxmox/virtual-machine` | Templates, LXC containers, and guests without a boot disk on `scsi0` or a network device on `net0`. | None : `VM.Audit` shows the guests. |
| `proxmox/storage` | Types other than `dir` and `nfs`. | None. |
| `aws/s3-bucket` | Nothing, up to 10,000 buckets. | `s3:ListAllMyBuckets`. The listing goes to `us-east-1`, or to `spec.values.listRegion`. |
| `cloudflare/r2-bucket` | Jurisdictions other than the default one and `eu`; buckets after the first 1,000 of each. | None. |
| `cloudflare/dns-record` | Types other than `A`, `AAAA`, `CNAME`, `TXT`, `MX` and `NS`; zones after the first 50; records after the first 5,000 of a zone. | `Zone: Read`. Only the zones that the token sees are listed. |
| `unifi/dns-record` | Types other than `A`, `AAAA`, `CNAME`, `TXT` and `MX`. | None. |
| `unifi/network` | Networks that the gateway does not manage. Only the DHCP mode is taken over, not the other DHCP settings. | None. |
| `unifi/firewall-zone`, `unifi/traffic-matching-list` | Nothing beyond the rule for every `unifi` resource. | None. |
| `unifi/firewall-policy` | Policies with a protocol or a filter that the kind cannot express. | None. |
| `unifi/acl-rule` | Rules that UniFi defines itself. | None. |
| `unifi/port-forward` | Nothing. The limit on sources of a rule is not taken over. | None. |
| `home-assistant/automation`, `home-assistant/scene` | Objects that the editors of the interface cannot reach, such as those of a package. | None. |
| `home-assistant/script` | The same, and the scripts whose entity ID was renamed. | None. |
| `truenas/dataset` | Pools, volumes and the datasets of the TrueNAS apps. Only the properties that the dataset sets itself are taken over. | None. |
| `truenas/smb-share` | The share of the user homes. | None. |
| `truenas/nfs-share`, `truenas/snapshot-task` | Nothing. | None. |
| Every `sonarr` and `radarr` resource | The settings that the API never returns, such as the API key of an indexer : reference a Secret before the first change. | None. |
| `sonarr/series`, `radarr/movie` | The options of the creation, and the monitoring of each season. | None. |
| `holyarrs/library-folder` | Nothing. | None. |
| Every `holyarrs` `*-config` resource | The fields that its descriptor lists as not managed. | None. |
| `holyarrs/downloader`, `holyarrs/source`, `holyarrs/media-server`, `holyarrs/subtitle-site`, `holyarrs/alert` | The credentials, which the API never returns : reference a Secret before the first change. | None. |
| `holyarrs/pick-rules` | The Quality Rules that HolyArrs ships. | None. |
| `holyarrs/schedule`, `holyarrs/own-trait`, `holyarrs/outside-list`, `holyarrs/followed-group`, `holyarrs/storage-group` | Nothing. | None. |
| `holyarrs/metadata-config`, `holyarrs/proxy-config`, `holyarrs/subtitle-translator-config`, `holyarrs/wetrakr-config` | The credentials, which the API never returns : reference a Secret before the first change. | None. |
| Every `unifi` resource | Objects that UniFi defines itself; objects after the first 200. | None. |

For a discovered Proxmox VE guest, `state` stays unset, so kbridge never starts or stops it. The resource name ends with the guest identifier, such as `web-100`, because two guests can share a name.

`cloudflare/secrets-store-secret` has no discovery : the API never returns the value of a secret, and the resource must name the Kubernetes Secret that holds it. `github/directory` has none either : it reads a folder and manages nothing.

Preview the result before you turn discovery on for these resources, as [Preview](#preview) shows.

To add discovery to a descriptor, see the [descriptor reference](descriptor-reference.md#discovery).
