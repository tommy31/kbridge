# Using kbridge without Kubernetes

You want to use kbridge and you run no Kubernetes cluster : Docker Compose is enough. This page goes from an empty folder to a first managed resource, then covers backups and the upgrades of kbridge and of k3s.

## How it works

kbridge talks to the Kubernetes API, which stores the resources, validates them against their schema, and keeps the identifier of each external object. It never needs a node or a pod, so two containers are enough.

| Container | Role |
|---|---|
| `k3s` | A [k3s](https://k3s.io) server started without its agent : the Kubernetes API and a SQLite database, in a container that needs no privilege. |
| `kbridge` | The controller, which reads the resources from that API and reconciles them with your gateway, NAS or DNS zone. |

You write YAML files in a `manifests` folder. k3s applies them at startup and whenever one changes, and kbridge reconciles them.

![Inside Docker Compose, k3s applies the manifests folder and stores the resources in the k3s-data volume, and kbridge reconciles them with the gateway, the NAS and the DNS zone.](images/without-kubernetes.png)

About this setup :

- `--disable-agent` is an experimental option of k3s, described in [Running agentless servers](https://docs.k3s.io/advanced#running-agentless-servers-experimental).
- The API server stays inside the Compose network : no port is published. kbridge connects with the administrator account of that server, which holds nothing but kbridge resources and their credentials.
- With one resource kind, k3s used about 250 MiB of memory and kbridge about 30 MiB on the test machine. With every kind enabled, k3s used about 470 MiB and kbridge about 60 MiB.

## What differs from a cluster

- Every `kubectl` command of the documentation runs inside the k3s container : `docker compose exec k3s kubectl ...`. The host needs nothing but Docker.
- The Helm chart is not installed, so its values do not apply. The Compose file holds the settings, and [Adding a resource kind](#adding-a-resource-kind) replaces the `providers` value.
- `spec.discovery` of a `ProviderConfig` reports `WorkloadUnavailable`, because it runs discovery in a pod. The `kbridge discover` command does the same work : see [Discovering existing objects](#discovering-existing-objects).
- One kbridge container runs, without a second replica.
- The recipes built on kro were not tried this way : kro is installed in a cluster, where it runs as a pod.

## Guided installation

The example manages a local DNS record of a UniFi gateway. Every provider follows the same steps : [Using another provider](#using-another-provider) tells what to change.

### Before you start

- Docker with the Compose plugin, version 2 or later.
- The address of the API to manage and its credentials : here a UniFi gateway, an API key and the site ID, which [UniFi DNS records](unifi-dns.md#prerequisites) shows how to get.

### 1. Create the folder

```bash
mkdir -p kbridge/manifests
cd kbridge
```

Save this file as `compose.yaml`. It is also in the repository, as [`examples/compose/compose.yaml`](examples/compose/compose.yaml).

```yaml
# kbridge without a Kubernetes cluster : a k3s server that runs no node stores the resources, and kbridge reconciles them.
name: kbridge

services:
  k3s:
    image: rancher/k3s:v1.37.4-k3s1
    command:
      - server
      # Without an agent, k3s starts no kubelet and no container runtime, so it needs no privilege and runs no pod.
      - --disable-agent
      # Nothing would run the packaged components, the scheduler or the network of a cluster without nodes.
      - --disable=coredns,servicelb,traefik,local-storage,metrics-server,runtimes,gateway-api-crd
      - --disable-cloud-controller
      - --disable-helm-controller
      - --disable-kube-proxy
      - --disable-network-policy
      - --disable-scheduler
      - --flannel-backend=none
      # The kbridge image runs as the user and group 65532, which must read the kubeconfig.
      - --write-kubeconfig-mode=640
      - --write-kubeconfig-group=65532
    volumes:
      # The state of every resource lives here : back this volume up.
      - k3s-data:/var/lib/rancher/k3s
      - kubeconfig:/etc/rancher/k3s
      # k3s applies the files of this folder at startup and whenever one changes.
      - ./manifests:/var/lib/rancher/k3s/server/manifests/kbridge:ro
    healthcheck:
      test: [CMD, kubectl, get, --raw=/readyz]
      interval: 5s
      timeout: 5s
      retries: 24
    restart: unless-stopped

  kbridge:
    image: ghcr.io/tommy31/kbridge:0.10.0
    command:
      - run
      - --descriptors=/providers
      # Without this flag, kbridge runs every resource kind, and each one needs its CRD.
      - --resources=unifi/dns-record
      - --namespace=kbridge
      - --kubeconfig=/etc/rancher/k3s/k3s.yaml
    # The kubeconfig names the API server as 127.0.0.1, which kbridge reaches by sharing the network of k3s.
    network_mode: service:k3s
    depends_on:
      k3s:
        condition: service_healthy
    volumes:
      - kubeconfig:/etc/rancher/k3s:ro
    restart: unless-stopped

volumes:
  k3s-data:
  kubeconfig:
```

### 2. Start the API server

```bash
docker compose up -d --wait k3s
```

The command returns once the API answers.

### 3. Install the CRDs

kbridge stores its credentials in the `kbridge` namespace, and each resource kind needs its CRD. `kbridge gen` prints the CRDs of the kinds that `--resources` lists : give it the same list as in `compose.yaml`.

```bash
docker compose exec k3s kubectl create namespace kbridge
docker compose run --rm -T kbridge gen --descriptors /providers --resources unifi/dns-record \
  | docker compose exec -T k3s kubectl apply -f -
```

```text
customresourcedefinition.apiextensions.k8s.io/providerconfigs.kbridge.io created
customresourcedefinition.apiextensions.k8s.io/records.dns.unifi.kbridge.io created
clusterrole.rbac.authorization.k8s.io/kbridge created
clusterrolebinding.rbac.authorization.k8s.io/kbridge created
role.rbac.authorization.k8s.io/kbridge created
rolebinding.rbac.authorization.k8s.io/kbridge created
```

The roles are those of a cluster installation. Nothing uses them here.

Or use Helm, version 3.8 or later, if the host has it. The chart holds the same CRDs, and `helm template` prints them without installing the chart, whose Deployment would have no node to run on :

```bash
helm template kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.10.0 --namespace kbridge \
  --set 'providers={unifi/dns-record}' --show-only templates/generated.yaml \
  | docker compose exec -T k3s kubectl apply -f -
```

`--version` is the tag of the kbridge image, and `providers` the list of `--resources`.

### 4. Start kbridge

```bash
docker compose up -d
docker compose ps --format 'table {{.Name}}\t{{.Image}}\t{{.Service}}\t{{.Status}}'
```

```text
NAME                IMAGE                            SERVICE   STATUS
kbridge-k3s-1       rancher/k3s:v1.37.4-k3s1         k3s       Up 2 minutes (healthy)
kbridge-kbridge-1   ghcr.io/tommy31/kbridge:0.10.0   kbridge   Up 5 seconds
```

`docker compose logs kbridge` shows a warning `discovery workloads unavailable`, which [What differs from a cluster](#what-differs-from-a-cluster) explains. If the status of `kbridge` is `Restarting` instead, a CRD is missing and the logs name it : run step 3 again with the list of `compose.yaml`.

### 5. Store the credentials

The API key goes in a Secret of the `kbridge` namespace. The command reads it from the keyboard, so neither the shell history nor a file holds it.

```bash
# The API key reaches kubectl on its standard input, never on a command line.
read -rs UNIFI_KEY
printf '%s' "$UNIFI_KEY" | docker compose exec -T k3s kubectl -n kbridge create secret generic unifi-api-key --from-file=value=/dev/stdin
unset UNIFI_KEY
```

### 6. Create the ProviderConfig

Save this file as `manifests/providerconfig-unifi.yaml`, with the address of your gateway and your site ID :

```yaml
# The endpoint is the address of the gateway followed by the path of the Network API.
# The API key comes from the Secret kbridge/unifi-api-key (key value); the UniFi descriptors read the site from values.siteId.
apiVersion: kbridge.io/v1alpha1
kind: ProviderConfig
metadata:
  name: unifi-home
spec:
  provider: unifi
  allowedNamespaces: [default]
  endpoint: https://unifi.example.internal/proxy/network/integration/v1
  credentials:
    source: Secret
    secretRef:
      name: unifi-api-key
  values:
    siteId: REPLACE_WITH_SITE_ID
```

k3s applies it within 15 seconds :

```bash
docker compose exec k3s kubectl get providerconfigs
```

```text
NAME         PROVIDER   DISCOVERED   AGE
unifi-home   unifi                   14s
```

A gateway with a self-signed certificate is refused by default : [Self-hosted APIs](operating.md#self-hosted-apis) gives the choices.

### 7. Create a first resource

Save this file as `manifests/dns.yaml`, with your own values :

```yaml
# UniFi assigns the identifier of this local A record, which kbridge stores in the kbridge.io/external-name annotation.
apiVersion: dns.unifi.kbridge.io/v1alpha1
kind: Record
metadata:
  name: nas
  namespace: default
spec:
  providerConfigRef: unifi-home
  forProvider:
    name: nas.home.arpa
    type: A
    content: 192.168.1.10
    ttl: 300
```

### 8. Check the result

```bash
docker compose exec k3s kubectl get records.dns.unifi.kbridge.io
```

```text
NAME   READY   SYNCED   EXTERNAL-NAME                          AGE
nas    True    True     601234f4-a655-4e0b-9551-b2931f2d4224   25s
```

The record now exists on the gateway. Change it in the UniFi console and kbridge puts the spec back at the next sync; change `content` in the file and kbridge updates the record.

### When a step fails

A file that k3s could not apply leaves an event, with the reason : a field that the schema refuses, or a kind whose CRD is missing.

```bash
docker compose exec k3s kubectl -n kube-system get events --field-selector involvedObject.kind=Addon
```

```text
LAST SEEN   TYPE      REASON                OBJECT      MESSAGE
7s          Warning   ApplyManifestFailed   addon/dns   Applying manifest at "/var/lib/rancher/k3s/server/manifests/kbridge/dns.yaml" failed: failed to update default/nas dns.unifi.kbridge.io/v1alpha1, Kind=Record for  kube-system/dns: Record.dns.unifi.kbridge.io "nas" is invalid: spec.forProvider: Invalid value: the content of an A record is an IPv4 address
```

A resource that exists but is not `Synced` tells why in its conditions and its events :

```bash
docker compose exec k3s kubectl describe records.dns.unifi.kbridge.io nas
```

- `ProviderConfigError`, with `ProviderConfig "unifi-home" not found` : the `ProviderConfig` does not exist. Either k3s could not apply its file, which the events above tell, or the resource names another one. The resource syncs as soon as the `ProviderConfig` exists, so the two files can arrive in any order.
- `CredentialsError` : the Secret is missing from the `kbridge` namespace, or lacks the key that the provider reads.
- `APIError` : the API refused the request. The message holds its answer.

[Status](operating.md#status) lists every reason.

## Working with the folder

Every 15 seconds, k3s compares the folder with what it applied. These rules were checked with k3s v1.37.4 :

| You | Result |
|---|---|
| Add a file, or change one | k3s applies it, and kbridge creates or updates the external objects. |
| Remove a resource from a file | The resource is deleted, and kbridge deletes the external object unless its `deletionPolicy` is `Orphan`. |
| Empty a file, leaving a comment at most | Every resource the file held is deleted the same way. |
| Delete a file | The resources stay, and kbridge keeps managing them. |

So to delete everything a file holds, empty the file first, check that its resources are gone, then delete it.

- Give each file a name that no other file of the folder has : k3s tells the files apart by their name.
- Keep each `ProviderConfig` in a file of its own, and delete the resources that use it before it. A resource cannot be deleted once its `ProviderConfig` is gone, because kbridge no longer has the credentials to delete the external object : put the `ProviderConfig` back and the deletion goes on.
- Keep the folder and `compose.yaml` in Git. Credentials never go in the folder : they stay in Secrets created as in step 5.

### Reading the state

```bash
docker compose run --rm -T kbridge list --kubeconfig /etc/rancher/k3s/k3s.yaml
```

```text
PROVIDER   KIND     NAMESPACE   NAME   PROVIDERCONFIG   READY   SYNCED   EXTERNAL-NAME                          AGE
unifi      Record   default     nas    unifi-home       True    True     601234f4-a655-4e0b-9551-b2931f2d4224   65s
```

`docker compose logs -f kbridge` follows the controller. [Operating kbridge](operating.md) describes the conditions, the events, drift, adoption and deletion, which work as in a cluster.

### Adding a resource kind

`--resources` takes a comma-separated list of `provider/resource` entries. `docker compose run --rm -T kbridge validate --descriptors /providers` lists them all.

1. Change the list in `compose.yaml`, for example `--resources=unifi/dns-record,unifi/network`.
2. Install the CRDs of the new list, then restart kbridge with it :

```bash
docker compose run --rm -T kbridge gen --descriptors /providers --resources unifi/dns-record,unifi/network \
  | docker compose exec -T k3s kubectl apply -f -
docker compose up -d
```

Without the flag kbridge runs every kind, and `gen` must then run without `--resources` too.

### Using another provider

Each provider page has a Setup section written for a cluster. Follow it with these changes :

- Skip the Helm step, and add the resources of the provider as [Adding a resource kind](#adding-a-resource-kind) shows.
- Put `docker compose exec -T k3s` in front of the `kubectl` command that creates the Secret.
- Save the `ProviderConfig` and the resources in `manifests` instead of applying them with `kubectl apply -f`.
- Use the `default` namespace, in `allowedNamespaces` and in the resources. Another namespace works once you create it : `docker compose exec k3s kubectl create namespace web`.

## Discovering existing objects

`kbridge discover` prints a resource for each object of the provider account that kbridge does not manage yet. Saved in the folder, they are applied like any other file :

```bash
docker compose run --rm -T kbridge discover --descriptors /providers --resources unifi/dns-record \
  --namespace kbridge --provider-config unifi-home --target-namespace default \
  --kubeconfig /etc/rancher/k3s/k3s.yaml > manifests/discovered.yaml
```

```yaml
---
apiVersion: dns.unifi.kbridge.io/v1alpha1
kind: Record
metadata:
  annotations:
    kbridge.io/external-name: 19f05150-15d0-455f-b1bd-230221e119b6
  labels:
    kbridge.io/discovered-by: unifi-home
  name: tv.home.arpa-a-19f05150
  namespace: default
spec:
  deletionPolicy: Orphan
  driftPolicy: Alert
  forProvider:
    content: 192.168.1.60
    enabled: true
    name: tv.home.arpa
    ttl: 300
    type: A
  providerConfigRef: unifi-home
```

The command only reads the provider API. A discovered resource reports drift without correcting it and leaves the object in place when deleted, until you change its two policies : [Discovering existing objects](discovery.md) explains them.

## Backup and restore

The `k3s-data` volume is the state of kbridge : the resources, the Secrets, and the identifier of the external object of each resource. Without it kbridge no longer knows which object belongs to which resource, and each one has to be [adopted](operating.md#adoption) again.

A restore needs the database of k3s and its token. The backup stops the two containers for a few seconds.

```bash
docker compose stop
docker compose run --rm -T --no-deps --entrypoint tar -v "$PWD:/backup" k3s \
  czf /backup/k3s-backup.tgz -C /var/lib/rancher/k3s server/db server/token
docker compose up -d
```

The archive holds the credentials of your providers in clear text. Store it as you would store them.

To restore, start from an empty `k3s-data` volume : a new machine, or this one after `docker compose down` and `docker volume rm kbridge_k3s-data`. Put `compose.yaml`, the `manifests` folder and the archive back in the folder, then :

```bash
docker compose run --rm -T --no-deps --entrypoint tar -v "$PWD:/backup:ro" k3s \
  xzf /backup/k3s-backup.tgz -C /var/lib/rancher/k3s
docker compose up -d
```

The resources come back with their identifiers.

## Upgrading kbridge

An image runs with the CRDs of its own version, so an upgrade installs them before it starts the new controller.

1. Read the notes of the [release](https://github.com/tommy31/kbridge/releases), and make a [backup](#backup-and-restore).
2. Change the tag of the `kbridge` image in `compose.yaml`.
3. Pull the image and install its CRDs, with the `--resources` list of `compose.yaml`. The Helm command of the installation does it too, with the new `--version` :

```bash
docker compose pull kbridge
docker compose run --rm -T kbridge gen --descriptors /providers --resources unifi/dns-record \
  | docker compose exec -T k3s kubectl apply -f -
```

4. Start the new controller and check the resources :

```bash
docker compose up -d kbridge
docker compose run --rm -T kbridge list --kubeconfig /etc/rancher/k3s/k3s.yaml
```

To go back, put the previous tag in `compose.yaml` and run steps 3 and 4 again. This was checked from 0.9.0 to 0.10.0 and back.

## Upgrading k3s

k3s follows the Kubernetes versions : `v1.37.4-k3s1` is Kubernetes 1.37.4. Across minor versions, move one at a time : the [k3s upgrade guide](https://docs.k3s.io/upgrades/manual) asks not to skip any.

1. Make a [backup](#backup-and-restore).
2. Change the tag of the `k3s` image in `compose.yaml`.
3. Pull the image and start it. Compose replaces the two containers, because kbridge shares the network of k3s :

```bash
docker compose pull k3s
docker compose up -d
```

4. Check the version and the resources :

```bash
docker compose exec k3s kubectl version
docker compose exec k3s kubectl get records.dns.unifi.kbridge.io
```

```text
Client Version: v1.37.4+k3s1
Kustomize Version: v5.8.1
Server Version: v1.37.4+k3s1
```

The database stays in the `k3s-data` volume and the new version reads it. This was checked from v1.36.8 to v1.37.4, with kbridge 0.10.0.

Going back to an older k3s on the same database was not checked. To go back, restore the backup of step 1 with the previous tag.

### Certificates

The certificates of k3s are valid for 365 days, and k3s renews those that expire within 120 days each time it starts, as [its documentation](https://docs.k3s.io/cli/certificate) describes. A container that runs for a year without a restart ends with expired certificates, and kbridge can no longer connect. An upgrade restarts it; without one, restart the two containers a few times a year :

```bash
docker compose restart
```

## Uninstalling

Delete the managed resources first, so that kbridge deletes the external objects whose `deletionPolicy` is `Delete` : empty the files of the resources, wait until `kbridge list` shows none, then remove the containers and their volumes.

```bash
docker compose run --rm -T kbridge list --kubeconfig /etc/rancher/k3s/k3s.yaml
docker compose down --volumes
```

Removing the volumes while resources remain leaves their external objects as they are.
