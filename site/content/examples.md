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
---
Each example is a working composition of kbridge resources with kro, with the files to apply.
