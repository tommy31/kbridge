---
title: Examples
layout: examples
headline: Whole platforms from one resource.
# Each example shows its files in tabs; doc is the name of its page in docs/, and path is relative to docs/.
examples:
  - id: talos-cluster
    title: Full Kubernetes cluster with UniFi network & Talos
    doc: talos-cluster
    text: One `TalosCluster` makes a UniFi zone and VLAN, its firewall policies, Proxmox VE guests cloned from a Talos template, and a Job that bootstraps the cluster.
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
    text: One `IngressDNS` publishes the host of an Ingress in Cloudflare. kro reads the Ingress without changing it, and kbridge creates the record, follows a new host or load balancer, and deletes the record with the instance. For the Ingresses you choose, it does what external-dns does for a whole cluster, with a record you can read with `kubectl`.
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
  - id: holyarrs-setup
    title: A media server set up from Git, without its web interface
    doc: holyarrs
    text: An empty HolyArrs gets its quality rules scored by TRaSH Guides, its library folders, its download client, an indexer through Prowlarr, Plex and its settings from plain resources. kbridge orders nothing, a resource whose dependency is missing recovers alone, and a setting changed in the web interface is put back.
    files:
      - label: ProviderConfig
        path: examples/holyarrs-setup/providerconfig.yaml
        lang: yaml
      - label: Quality rules
        path: examples/holyarrs-setup/quality-rules.yaml
        lang: yaml
      - label: Library folders
        path: examples/holyarrs-setup/library-folders.yaml
        lang: yaml
      - label: Integrations
        path: examples/holyarrs-setup/integrations.yaml
        lang: yaml
      - label: Settings
        path: examples/holyarrs-setup/settings.yaml
        lang: yaml
      - label: Secrets
        path: examples/holyarrs-setup/secrets.sh
        lang: bash
  - id: holyarrs-import
    title: The library of Radarr and Sonarr taken over, once
    doc: holyarrs
    text: One `Import` for each old app brings its titles into HolyArrs with the folder they are in. kbridge reads the app, tests the import, starts it from the tested plan and waits for its end. No file is moved or renamed, and the groups that other resources manage are left out.
    files:
      - label: Imports
        path: examples/holyarrs-setup/imports.yaml
        lang: yaml
      - label: Quality rules
        path: examples/holyarrs-setup/quality-rules.yaml
        lang: yaml
      - label: Library folders
        path: examples/holyarrs-setup/library-folders.yaml
        lang: yaml
---
Each example lists the files to apply. Some compose kbridge resources with kro, others are plain resources.
