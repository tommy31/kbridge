# Web interface

`kbridge ui` serves a web page that shows what kbridge manages in a cluster: the state of every managed resource, the reason of each failure, and the difference between what you declared and what the provider API reports.

The interface is read-only. It changes neither the cluster nor the external objects, and it never reads a Secret. It needs no descriptor: it finds the kinds of kbridge by the label of their CRDs, so it also shows the kinds of your own providers.

## On your workstation

```bash
./bin/kbridge ui
```

```text
kbridge ui: http://127.0.0.1:8090
```

It reads the kubeconfig as `kubectl` does, with your own permissions: the account needs to list the CRDs, the `ProviderConfig`s and the managed resources. A kind that it cannot read is reported at the top of the page, and the others are still shown.

| Flag | Required | Default | Description |
|---|---|---|---|
| `--kubeconfig` | no | `KUBECONFIG`, then `~/.kube/config` | Kubeconfig file. In a pod without one, kbridge uses the service account. |
| `--context` | no | current context | Kubeconfig context. |
| `--addr` | no | `127.0.0.1:8090` | Address to listen on. See [Who can read the page](#who-can-read-the-page) before you change it. |
| `--logos` | no | `true` | Show the logo of each provider. See [Logos](#logos). |
| `--map` | no | `false` | Add the *Map* tab. See [Map](#map). |
| `--probe` | no | `false` | With `--map`, ask each route whether it answers. See [Measures](#measures). |

## What the page shows

The resources are in drawers: category, then provider, then namespace, then kind. A closed drawer still counts its resources by state, so that a failure stays visible. A drawer without a sibling opens by itself, a search or a state opens every drawer that matches, and the browser remembers the ones that you open or close. *List* shows all the resources in one table instead.

Each counter filters the resources by state:

| State | Meaning |
|---|---|
| In sync | The external object matches the spec, or its drift is ignored by the drift policy. |
| Drifted | The external object was changed or deleted outside kbridge, and the difference remains. |
| Failing | The last sync failed. The line gives the reason and the message of the condition. |
| Pending | The controller has not handled the current spec yet. A resource that stays here usually means that the controller does not run, or does not enable this kind. |
| Deleting | The resource is being deleted. |

The *Policies* column shows what kbridge does with the resource: its drift policy, for a change made outside, then its deletion policy. *Default* means that the resource sets no drift policy, so the one of its descriptor applies. The search also finds a policy, such as `orphan`.

Select a resource to compare its fields: the declared value from `spec.forProvider`, and the observed one from `status.atProvider`. The fields that differ come first. A field *not reported by the API* cannot be compared, and one *not declared* is left to the provider.

The observed values date from the last sync of the controller, which the page shows. The page itself refreshes every 15 seconds while its tab is visible, and all the open pages share one reading of the cluster every 5 seconds at most.

### Categories

The providers are sorted by what they are mostly used for. The categories order the *Resources* tab, the `ProviderConfig`s and the frames of the [map](#map), and one of the filters selects a category.

| Category | Providers that kbridge ships or recognises by name |
|---|---|
| Hypervisors | `proxmox`, `vsphere`, `xcp-ng`, `harvester`, `incus` |
| Storage | `truenas`, `synology`, `minio`, `ceph` |
| Cloud | `aws`, `azure`, `gcp`, `hetzner`, `ovh`, `scaleway`, `digitalocean` |
| Network | `unifi`, `opnsense`, `pfsense`, `mikrotik`, `netbox` |
| DNS and CDN | `cloudflare`, `powerdns`, `pi-hole`, `adguard-home`, `fastly` |
| Identity and secrets | `authentik`, `keycloak`, `vault` |
| Databases | `postgresql`, `mysql`, `mongodb` |
| Monitoring | `grafana`, `uptime-kuma`, `datadog` |
| Developer tools | `github`, `gitlab`, `forgejo`, `harbor` |
| Home automation | `home-assistant` |
| Other | Every other provider |

For a provider of your own, or to move one, set the category on its `ProviderConfig`. Any other name makes a new category:

```yaml
metadata:
  annotations:
    kbridge.io/category: Monitoring
```

### Logos

The logo of a provider is the file of the same name in [Dashboard Icons](https://github.com/homarr-labs/dashboard-icons), so a provider of your own gets one too when the collection has it. The others show their first letter.

Your browser loads the logos from `cdn.jsdelivr.net`, which therefore sees your address and the names of the providers. Start the interface with `--logos=false` to load nothing from another site.

## Map

`kbridge ui --map` adds a tab that joins what kbridge manages with what Kubernetes runs: every managed resource, the workload that serves each route, what it depends on, and where it runs. Without the flag, the tab is absent and the interface reads nothing more.

The map is drawn at each reading, from the managed resources and from the objects of Kubernetes. There is nothing to configure for these relations:

| Relation | Source |
|---|---|
| Route, ingress class, workload | `Ingress`, `Service`, and the load balancer address or the arguments of the ingress controller |
| Route, login or filter | Traefik `Middleware` (`forwardAuth`, plugins), or the `auth-url` annotation of ingress-nginx |
| Workload, workload | A `Service` named in the variables or the arguments of a container |
| Workload, volume, storage | `PersistentVolumeClaim`, `PersistentVolume`, NFS volumes, and the replicas of Longhorn |
| Volume, managed resource | The path of an NFS volume, inside a TrueNAS `Dataset` or a resource that reports a `path`, on the server of its `ProviderConfig` |
| Managed resource, what holds it | The `node` of its status for a hypervisor, or else what the endpoint of its `ProviderConfig` leads to |
| Route, DNS record | A `Record` whose name is the host of the route |
| Workload, node, host | The pods, then the Proxmox `VirtualMachine` that kbridge manages under the name of the node, or else the label `topology.kubernetes.io/zone` |
| External service, device | `Service` without a selector, and its `EndpointSlice` |
| `ProviderConfig`, route, `Service` or device | The host of its endpoint |

A dependency configured elsewhere is not visible: in a Secret, a ConfigMap, a file, or the application itself. Declare it with an annotation on the resource that has it:

```yaml
metadata:
  annotations:
    kbridge.io/depends-on: mqtt:1883, databases/postgresql
```

- The annotation works on a workload or its pod template, a `Service` (for the workloads behind it), an `Ingress` (for its routes), a `PersistentVolumeClaim`, and any resource that kbridge manages.
- Each name is that of a workload, or else of a `Service`, a managed resource, a volume or a route, in the same namespace unless you write `namespace/name`. The port is optional.
- A name that leads to nothing is listed in the panel, under *Declared dependencies not found*.

### Ports

The boxes show the ports that a `Service` leads to, or else all the ports that the containers declare. The box of a route shows the port of the workload behind it. Select an item to see each port with its name, its protocol, and the `Service`, node port or host port that exposes it.

The table of the dependencies gives the port that each relation uses. It is the port that the target listens on, not the one of the `Service` in front of it. It is empty when nothing tells it, for example when the host and the port are in separate variables and the `Service` has several ports.

The overview is sorted by the [category](#categories) of the providers. It has a frame for each host, with the `ProviderConfig` of its hypervisor. The routes stand on the side of their ingress class, in its colour, and between them the workloads that others depend on. Longhorn has a frame of its own, with a box for each node that holds replicas, so a volume leads to all of its copies. Each device or API that kbridge manages has a frame too, with its resources: more than six of one kind share a box. *All workloads* shows every item.

Click on a frame, outside its boxes, to close it like a drawer. A closed frame keeps its name and its nodes, counts what it holds and what goes wrong inside, and gathers the lines of its content. Your browser remembers the closed frames.

The dots on the lines go from an item to what it needs. They show the direction of the dependencies at a constant speed, not a measured traffic. None goes to or from an item that is failing or inactive, and they are red where a failure spreads. *Flow* stops them, and they do not move when your system asks for less motion.

A device has the name of the `ProviderConfig` that reaches it, or else of the only `Service` that points to it. The interface cannot ask the device itself. Set another name on the `ProviderConfig`:

```yaml
metadata:
  annotations:
    kbridge.io/display-name: attic-nas
```

### Dependencies

Select any item to see only its dependencies: what uses it on the left, what it needs on the right, down to the hosts, and the table of these relations. The panel gives its state, its root cause and the impact of its failure, and opens the details of a managed resource. The *Back to map* tab returns to the overview, and the back button of the browser to the previous view.

### Stacks

A stack is what is deployed together. The list at the top of the map shows the dependencies of a whole stack in the same way. The address of the page keeps the stack, for example `#map/nextcloud`.

The name of the stack is the Argo CD application, or else the label `app.kubernetes.io/part-of` or `app.kubernetes.io/instance`, the Helm release, or the name of the workload.

### Incidents

| State | Meaning |
|---|---|
| Operational | No problem is known, neither here nor in what the item depends on. |
| Degraded | The item works with less than expected: a replica is missing, a node is cordoned, some managed resources are not synced. |
| Failing | No pod is ready, the node does not report, the volume has no replica left, or the API does not answer. |
| Drifted, Not synced, Pending, Deleting | The state of a managed resource, as in the *Resources* tab. It is not an incident. |
| Interrupted | The route does not answer, as [measured](#measures), because of something else that is failing. The workload behind it has the same state. |
| Impacted | The item depends on something that is failing, and still answers or is not measured. |
| Inactive | The workload is scaled to zero, or the virtual machine is stopped. |
| Not monitored | Nothing observes the item, such as a device that no `ProviderConfig` reaches. |

An incident is a failing or degraded item that no other explains, with the services that it interrupts and their addresses: when a host is lost, the map shows one incident, the host, with everything that it interrupts. When kbridge cannot sync some resources of a `ProviderConfig`, the incident is on the `ProviderConfig`.

Without `--probe`, the map only shows what Kubernetes and kbridge observe: an application that answers with errors while its pod is ready remains operational. A device is only seen through the resources of its `ProviderConfig`, so at the pace of their syncs. The map cannot show the loss of the API server, nor of the host that runs the interface.

### Measures

With `--probe`, the interface asks each route whether it answers, instead of supposing it from the dependencies. The measure tells that a service is interrupted, and the dependencies tell why. A route that fails although everything behind it looks healthy is an incident of its own.

- Each route gets one GET request, at most every minute and only while somebody looks at the map. The request has the user agent `kbridge-ui` and no credential. It follows no redirect, so that it never reaches a login page that would block it, and nothing is read from the answer but its status.
- A route is down when it answers with a status of 500 or more, closes the connection, or stays silent for 10 seconds, twice in a row. Any other status, such as 302, 401 or 404, is an answer.
- The interface asks the name of the route first. When it leads nowhere, or to a machine with another certificate, it asks the ingress controller directly. This is common for a public address seen from inside its own network. The measure then does not cover the DNS nor the router.
- A route that was never reached is *not measured*, and so is an application behind a login, because only the login answers. The panel lists both.

The request asks the page of the readiness probe of the workload, or else of its liveness probe, when it is an HTTP probe on the port that the route leads to. Without one, it asks the root of the route, where a redirect or a static page may answer while the application is broken. Give another path on the `Ingress`, or `"false"` to ask nothing:

```yaml
metadata:
  annotations:
    kbridge.io/probe: /healthz
```

What has no route, such as a database, is judged by its pods, so by the result of their readiness probe. Without a readiness probe, a pod is ready as soon as it starts: the panel tells it.

The interface sends these requests to every host that an `Ingress` names. Do not enable the option if people whom you do not trust can create one.

## In the cluster

`deploy/ui` holds an optional deployment. `kubectl apply -k deploy` does not install it.

```bash
kubectl apply -k deploy/ui
kubectl -n kbridge port-forward service/kbridge-ui 8090:80
```

The page is then on <http://localhost:8090>. Set the same image as the controller in `deploy/ui/kustomization.yaml`.

For the [map](#map), apply `deploy/ui-map` instead. It adds the flag `--map`, and a `ClusterRole` that lists the nodes, pods, services, volumes, workloads, ingresses, Traefik middlewares and Longhorn volumes. Add `--probe` to the arguments of the container for the [measures](#measures): its pod needs to reach the ingress controllers.

`deploy/ui/rbac.yaml` lets the interface read the kinds of the shipped providers, the `ProviderConfig`s and the CRDs, and nothing else. For your own set of descriptors, generate it:

```bash
./bin/kbridge gen --ui --descriptors providers --service-account kbridge-ui > deploy/ui/rbac.yaml
```

## Who can read the page

The interface has no login. Whoever reaches it reads the spec and the status of every managed resource that its account can read. With `--map`, they also read the names, the state and the addresses of the workloads, the nodes and the devices. The interface looks for the names of Services in the variables of the containers, and returns no variable.

- On a loopback address, the default, only your machine reaches it. It also refuses the requests addressed to any other name, so that a web site you visit cannot read it.
- On any other address, put it behind a proxy that authenticates the users, such as an ingress with forward authentication or an OAuth2 proxy. The page uses relative URLs, so the proxy may serve it under a path that ends with `/`.
- In a cluster, the `Service` is reachable from every pod. Add a `NetworkPolicy` that admits only the proxy if the pods are not all trusted.
