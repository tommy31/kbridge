---
title: Examples
layout: examples
headline: Whole platforms from one resource.
# Each example shows its files in tabs; doc is the name of its page in docs/, and path is relative to docs/.
# tags name what the example uses; a tag that is also a provider of the Providers page links the two pages.
examples:
  - id: talos-cluster
    tags: [UniFi, Proxmox VE, kro]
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
  - id: home-network
    tags: [UniFi, kro]
    title: A whole UniFi network, with firewall rules between VLANs
    doc: unifi-network
    text: One `HomeNetwork` lists the VLANs of a site and the traffic allowed between them. Each VLAN gets its own zone, so UniFi keeps them closed to each other, and each rule becomes a firewall policy from one zone to the ports of another. Internet access is one flag per VLAN.
    files:
      - label: Instance
        path: examples/kro/home-network.yaml
        lang: yaml
      - label: ResourceGraphDefinition
        path: examples/kro/home-network-rgd.yaml
        lang: yaml
      - label: RBAC
        path: examples/kro/rbac.yaml
        lang: yaml
  - id: ingress-dns
    tags: [Cloudflare, kro]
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
  - id: radarr-copy
    tags: [Radarr]
    title: The configuration of a Radarr, copied to another
    doc: radarr
    text: Discovery reads every object of a Radarr and writes one resource for each. A short rewrite points them to a second instance, which receives the same root folders, naming, quality definitions, profiles, custom formats and import lists. The first instance is only read.
    files:
      - label: Commands
        path: examples/radarr-copy/copy.sh
        lang: bash
      - label: Rewrite
        path: examples/radarr-copy/copy.yq
        lang: yaml
      - label: ProviderConfigs
        path: examples/radarr-copy/providerconfigs.yaml
        lang: yaml
  - id: sonarr-copy
    tags: [Sonarr]
    title: The configuration of a Sonarr, copied to another
    doc: sonarr
    text: Discovery reads every object of a Sonarr and writes one resource for each. A short rewrite points them to a second instance, which receives the same root folders, naming, quality definitions, profiles, custom formats and metadata consumers. In a test on an empty Sonarr, 149 resources were in place after about 11 minutes. The first instance is only read.
    files:
      - label: Commands
        path: examples/sonarr-copy/copy.sh
        lang: bash
      - label: Rewrite
        path: examples/sonarr-copy/copy.yq
        lang: yaml
      - label: ProviderConfigs
        path: examples/sonarr-copy/providerconfigs.yaml
        lang: yaml
  - id: radarr-trash
    tags: [Radarr, GitHub, kro]
    title: TRaSH Guides profiles in Radarr, in place of Configarr
    doc: trash-guides
    text: One `RadarrTrashProfiles` names the profiles of the TRaSH Guides to install. kbridge reads the guides from GitHub, kro turns them into custom formats and quality profiles with their scores, and kbridge creates them in Radarr and reverts a change made by hand. A change in the guides reaches Radarr without a new manifest.
    files:
      - label: Instance
        path: examples/kro/radarr-trash-profiles.yaml
        lang: yaml
      - label: ResourceGraphDefinition
        path: examples/kro/radarr-trash-profiles-rgd.yaml
        lang: yaml
      - label: GitHub ProviderConfig
        path: examples/providerconfig-github.yaml
        lang: yaml
      - label: RBAC
        path: examples/kro/rbac.yaml
        lang: yaml
---
Each example lists the files to apply. Most compose kbridge resources with kro.
