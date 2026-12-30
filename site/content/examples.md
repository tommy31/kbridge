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
  - id: published-service
    tags: [UniFi, kro]
    title: A service opened to the internet, with its name on the local network
    doc: unifi-port-forward
    text: One `PublishedService` forwards a port of the gateway to a service and gives its public name the local address. The devices of the house then reach the service directly, and the rest of the world comes in through the forwarded port.
    files:
      - label: Instance
        path: examples/kro/published-service.yaml
        lang: yaml
      - label: ResourceGraphDefinition
        path: examples/kro/published-service-rgd.yaml
        lang: yaml
      - label: RBAC
        path: examples/kro/rbac.yaml
        lang: yaml
  - id: iot-vlan
    tags: [UniFi]
    title: A VLAN for connected devices that only reach Home Assistant
    doc: unifi-network
    text: Cameras, plugs and speakers go in a zone of their own. UniFi keeps that zone closed, one policy lets the devices reach Home Assistant and its MQTT broker, and another lets the main network open connections to them. They get no internet access.
    files:
      - label: Zone
        path: examples/unifi-iot/zone.yaml
        lang: yaml
      - label: Network
        path: examples/unifi-iot/network.yaml
        lang: yaml
      - label: To Home Assistant
        path: examples/unifi-iot/to-home-assistant.yaml
        lang: yaml
      - label: From the main network
        path: examples/unifi-iot/from-home.yaml
        lang: yaml
  - id: local-names
    tags: [UniFi, kro]
    title: A local name for each service behind a reverse proxy
    doc: unifi-dns
    text: One `LocalNames` lists the services of a home. The reverse proxy gets an A record on the gateway and each service a CNAME to it, so `nas.home.arpa` and `plex.home.arpa` answer on the local network and moving the proxy changes one address.
    files:
      - label: Instance
        path: examples/kro/local-names.yaml
        lang: yaml
      - label: ResourceGraphDefinition
        path: examples/kro/local-names-rgd.yaml
        lang: yaml
      - label: RBAC
        path: examples/kro/rbac.yaml
        lang: yaml
  - id: ingress-local-dns
    tags: [UniFi, kro]
    title: Local DNS records that follow an Ingress
    doc: unifi-dns
    text: One `IngressLocalDNS` publishes the host of an Ingress on the UniFi gateway. kro reads the Ingress without changing it, and kbridge keeps the record on its host and on the address of its load balancer.
    files:
      - label: Instance
        path: examples/kro/ingress-local-dns.yaml
        lang: yaml
      - label: ResourceGraphDefinition
        path: examples/kro/ingress-local-dns-rgd.yaml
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
  - id: torrent-port
    tags: [qBittorrent, kro]
    title: The port of qBittorrent kept on the one a VPN forwards
    doc: qbittorrent
    text: A VPN that forwards a port often gives a new one at each connection. One `TorrentPort` holds that port, kbridge writes it in the preferences of qBittorrent and puts it back when someone changes it in the web interface. Whatever learns the new port patches the resource.
    files:
      - label: Instance
        path: examples/kro/torrent-port.yaml
        lang: yaml
      - label: ResourceGraphDefinition
        path: examples/kro/torrent-port-rgd.yaml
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
  - id: radarr-setup
    tags: [Radarr]
    title: A Radarr driven by kbridge resources, from scratch
    doc: radarr
    text: A new Radarr gets its settings, a root folder, a download client, an indexer, a quality profile and a first movie from resources, one manifest for each part. The secrets stay in Kubernetes Secrets.
    files:
      - label: Secrets
        path: examples/radarr-setup/secrets.sh
        lang: bash
      - label: ProviderConfig
        path: examples/radarr-setup/providerconfig.yaml
        lang: yaml
      - label: Settings
        path: examples/radarr-setup/settings.yaml
        lang: yaml
      - label: Library
        path: examples/radarr-setup/library.yaml
        lang: yaml
      - label: Downloads
        path: examples/radarr-setup/downloads.yaml
        lang: yaml
      - label: Profiles
        path: examples/radarr-setup/profiles.yaml
        lang: yaml
      - label: Movie
        path: examples/radarr-setup/movies.yaml
        lang: yaml
  - id: radarr-chart
    tags: [Radarr, GitHub, UniFi, kro]
    title: A Helm chart for every resource of a Radarr, with TRaSH profiles and its DNS name
    doc: radarr
    text: One release installs the settings of a Radarr, its folders, qBittorrent and an indexer as kbridge resources. Two kro types do the rest. `RadarrTrashProfiles` keeps the quality profiles on the TRaSH Guides, and `IngressLocalDNS` keeps a record of the UniFi gateway on the host of its Ingress.
    files:
      - label: Values
        path: examples/radarr-chart/values.yaml
        lang: yaml
      - label: TRaSH profiles
        path: examples/radarr-chart/templates/trash-profiles.yaml
        lang: yaml
      - label: DNS
        path: examples/radarr-chart/templates/dns.yaml
        lang: yaml
      - label: ProviderConfig
        path: examples/radarr-chart/templates/providerconfig.yaml
        lang: yaml
      - label: Settings
        path: examples/radarr-chart/templates/settings.yaml
        lang: yaml
      - label: Library
        path: examples/radarr-chart/templates/library.yaml
        lang: yaml
      - label: Integrations
        path: examples/radarr-chart/templates/integrations.yaml
        lang: yaml
  - id: sonarr-setup
    tags: [Sonarr, GitHub, kro]
    title: An empty Sonarr set up from Git, without its web interface
    doc: sonarr
    text: An empty Sonarr gets its root folders, a quality profile of the TRaSH Guides, qBittorrent, an indexer through Prowlarr and its settings from resources. One `SonarrTrashProfiles` names the profile, kbridge reads the guides from GitHub and kro creates the custom formats, then the profile that scores them.
    files:
      - label: TRaSH profiles
        path: examples/sonarr-setup/trash-profiles.yaml
        lang: yaml
      - label: ResourceGraphDefinition
        path: examples/kro/sonarr-trash-profiles-rgd.yaml
        lang: yaml
      - label: ProviderConfig
        path: examples/sonarr-setup/providerconfig.yaml
        lang: yaml
      - label: GitHub
        path: examples/sonarr-setup/github.yaml
        lang: yaml
      - label: Library
        path: examples/sonarr-setup/library.yaml
        lang: yaml
      - label: Delay profile
        path: examples/sonarr-setup/delay-profile.yaml
        lang: yaml
      - label: Integrations
        path: examples/sonarr-setup/integrations.yaml
        lang: yaml
      - label: Settings
        path: examples/sonarr-setup/settings.yaml
        lang: yaml
      - label: Secrets
        path: examples/sonarr-setup/secrets.sh
        lang: bash
  - id: sonarr-chart
    tags: [Sonarr, GitHub, UniFi, kro]
    title: A Helm chart for every resource of a Sonarr, with TRaSH profiles and its DNS name
    doc: sonarr
    text: One release installs the settings of a Sonarr, its folders, qBittorrent and an indexer as kbridge resources. Two kro types do the rest. `SonarrTrashProfiles` keeps the quality profiles on the TRaSH Guides, and `IngressLocalDNS` keeps a record of the UniFi gateway on the host of its Ingress.
    files:
      - label: Values
        path: examples/sonarr-chart/values.yaml
        lang: yaml
      - label: TRaSH profiles
        path: examples/sonarr-chart/templates/trash-profiles.yaml
        lang: yaml
      - label: DNS
        path: examples/sonarr-chart/templates/dns.yaml
        lang: yaml
      - label: ProviderConfig
        path: examples/sonarr-chart/templates/providerconfig.yaml
        lang: yaml
      - label: Settings
        path: examples/sonarr-chart/templates/settings.yaml
        lang: yaml
      - label: Library
        path: examples/sonarr-chart/templates/library.yaml
        lang: yaml
      - label: Integrations
        path: examples/sonarr-chart/templates/integrations.yaml
        lang: yaml
      - label: Delay profile
        path: examples/sonarr-chart/templates/delay-profile.yaml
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
