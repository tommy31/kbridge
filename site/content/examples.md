---
title: Examples
layout: examples
headline: Whole platforms from one resource.
# Each example shows its files in tabs; doc is the name of its page in docs/, and path is relative to docs/.
examples:
  - id: talos-cluster
    title: Full Kubernetes cluster with UniFi network & Talos
    doc: talos-cluster
    text: One `TalosCluster` makes a UniFi zone and VLAN, its firewall policies, Proxmox VE guests cloned from a Talos template, and a Job that bootstraps the cluster. It ran end to end on a UDM Pro and Proxmox VE 9.
    files:
      - label: Cluster
        path: examples/talos-cluster/talos-cluster.yaml
        lang: yaml
      - label: ResourceGraphDefinition
        path: examples/talos-cluster/talos-cluster-rgd.yaml
        lang: yaml
      - label: RBAC
        path: examples/talos-cluster/rbac.yaml
        lang: yaml
      - label: Bootstrap script
        path: examples/talos-cluster/bootstrap/bootstrap.sh
        lang: bash
      - label: Dockerfile
        path: examples/talos-cluster/bootstrap/Dockerfile
        lang: docker
  - id: ingress-dns
    title: DNS records that follow an Ingress, in place of external-dns
    doc: cloudflare-dns
    text: One `IngressDNS` publishes the host of an Ingress in Cloudflare. kro reads the Ingress without changing it, and kbridge creates the record, follows a new host or load balancer, and deletes the record with the instance. It does for the Ingresses you choose what external-dns does for a whole cluster, with a record you can read with `kubectl`. On a local cluster, a change of the Ingress reached Cloudflare within two seconds.
    files:
      - label: Instance
        path: examples/kro/ingress-dns.yaml
        lang: yaml
      - label: ResourceGraphDefinition
        path: examples/kro/ingress-dns-rgd.yaml
        lang: yaml
      - label: RBAC
        path: examples/kro/rbac.yaml
        lang: yaml
---
Each example is a working composition of kbridge resources with kro, with the files to apply.
