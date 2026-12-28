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

## What the page shows

The resources are in drawers: provider, then namespace, then kind. A closed drawer still counts its resources by state, so that a failure stays visible. A drawer without a sibling opens by itself, a search or a state opens every drawer that matches, and the browser remembers the ones that you open or close. *List* shows all the resources in one table instead.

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

### Logos

The logo of a provider is the file of the same name in [Dashboard Icons](https://github.com/homarr-labs/dashboard-icons), so a provider of your own gets one too when the collection has it. The others show their first letter.

Your browser loads the logos from `cdn.jsdelivr.net`, which therefore sees your address and the names of the providers. Start the interface with `--logos=false` to load nothing from another site.

## In the cluster

`deploy/ui` holds an optional deployment. `kubectl apply -k deploy` does not install it.

```bash
kubectl apply -k deploy/ui
kubectl -n kbridge port-forward service/kbridge-ui 8090:80
```

The page is then on <http://localhost:8090>. Set the same image as the controller in `deploy/ui/kustomization.yaml`.

`deploy/ui/rbac.yaml` lets the interface read the kinds of the shipped providers, the `ProviderConfig`s and the CRDs, and nothing else. For your own set of descriptors, generate it:

```bash
./bin/kbridge gen --ui --descriptors providers --service-account kbridge-ui > deploy/ui/rbac.yaml
```

## Who can read the page

The interface has no login. Whoever reaches it reads the spec and the status of every managed resource that its account can read.

- On a loopback address, the default, only your machine reaches it. It also refuses the requests addressed to any other name, so that a web site you visit cannot read it.
- On any other address, put it behind a proxy that authenticates the users, such as an ingress with forward authentication or an OAuth2 proxy. The page uses relative URLs, so the proxy may serve it under a path that ends with `/`.
- In a cluster, the `Service` is reachable from every pod. Add a `NetworkPolicy` that admits only the proxy if the pods are not all trusted.
