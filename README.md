<p align="center">
  <picture>
    <source media="(prefers-color-scheme : dark)" srcset="site/static/kbridge-dark.svg">
    <img src="site/static/kbridge.svg" alt="kbridge" width="280">
  </picture>
</p>

# kbridge

kbridge is one Kubernetes controller for any HTTP API. A YAML descriptor says how to read, create, update and delete an object of the API, and kbridge turns it into a custom resource that it keeps in sync and watches for drift. Adding a provider or a resource kind needs no Go code.

![YAML descriptors give the CRDs and RBAC through kbridge gen, and tell kbridge how to call UniFi, Cloudflare, Proxmox VE and AWS over HTTP; kbridge reconciles each Record and handles drift with Reapply, Alert or Ignore.](docs/images/overview.png)

Documentation : [kbridge.no-sla.site](https://kbridge.no-sla.site).

> **Status : early development**

## How kbridge differs from Crossplane

> **kbridge is for the HTTP API that nobody wrote a provider for : a home gateway, a NAS, an internal service.**

[Crossplane](https://www.crossplane.io) also manages external resources from Kubernetes, and kbridge borrows its conventions : `forProvider`, a `ProviderConfig`, the external-name annotation. Anyone who knows Crossplane can read a kbridge manifest right away. The two tools differ in how a provider is made and in how much they cover.

| | Crossplane | kbridge |
|---|---|---|
| A provider is | A program with its own controllers, installed as a package. | A folder of YAML descriptors that one controller reads. |
| Adding a resource kind | Code to write or generate, then a provider release. | One descriptor and its test cases, without Go. |
| What runs | The Crossplane core, plus a pod for each provider. | One controller for every provider. |
| Composition | Built in, with compositions and functions. | Left to a tool such as [kro](docs/composing-with-kro.md), or to Crossplane itself. |
| Catalogue | The large clouds, with thousands of resource kinds. | A few dozen kinds, mostly for APIs that have no provider elsewhere. |

![With other tools each provider is a program of its own; with kbridge one controller reads a folder of YAML for each provider.](docs/images/one-controller.png)

A resource is described with the [descriptor reference](docs/descriptor-reference.md), and `kbridge test` checks the descriptor without a cluster.

The two can run in the same cluster. A kbridge resource is an ordinary custom resource with standard conditions, so a Crossplane composition can create it next to the managed resources of a Crossplane provider.

## How it works

1. `kbridge gen` turns the descriptors into CRDs and RBAC.
2. `kbridge run` starts one controller per enabled resource kind.
3. For each custom resource, the controller resolves its `ProviderConfig` and credentials, reads the external object, creates it when absent, compares it with `spec.forProvider`, and calls the update operation for the fields that differ.
4. The result goes to `status` : conditions `Ready` and `Synced`, and the observed state in `status.atProvider`. Drift also produces Kubernetes events, log lines and Prometheus metrics.

## Quick start

Install the controller with Helm, with the providers you need :

```bash
helm upgrade --install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.10.0 \
  --namespace kbridge --create-namespace --set 'providers={cloudflare}'
```

[Installing kbridge with Helm](docs/helm.md) then goes from the Secret to a first resource, with the output to expect at each step.

No cluster ? [Using kbridge without Kubernetes](docs/without-kubernetes.md) runs it with Docker Compose and a folder of YAML files.

## Documentation

- Get started : [Helm installation](docs/helm.md), [without Kubernetes](docs/without-kubernetes.md), [operating kbridge](docs/operating.md), [discovering existing objects](docs/discovery.md), [writing a provider](docs/writing-a-provider.md).
- Providers : [Cloudflare DNS](docs/cloudflare-dns.md), [R2](docs/cloudflare-r2.md) and [Secrets Store](docs/cloudflare-secrets-store.md), [Proxmox VE](docs/proxmox-vm.md), [UniFi DNS](docs/unifi-dns.md), [port forwards](docs/unifi-port-forward.md) and [networks](docs/unifi-network.md), [Home Assistant](docs/home-assistant.md), [TrueNAS](docs/truenas.md), [Sonarr](docs/sonarr.md), [Radarr](docs/radarr.md), [HolyArrs](docs/holyarrs.md), [GitHub](docs/github.md).
- Recipes : [composing with kro](docs/composing-with-kro.md), [TRaSH Guides profiles](docs/trash-guides.md), [a full cluster with UniFi and Talos](docs/talos-cluster.md).
- Reference : [descriptors](docs/descriptor-reference.md), [commands](docs/commands.md).
- Contribute : [contributing](docs/contributing.md).

## License

kbridge is licensed under the [Apache License 2.0](LICENSE). The copyright notice is in [NOTICE](NOTICE).
