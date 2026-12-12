---
title: Roadmap
layout: roadmap
headline: Where kbridge is going.
# Milestones come oldest first; status is done, now, next or later, when is free text and text is Markdown.
milestones:
  - title: One controller, YAML descriptors
    status: done
    text: A single controller runs every resource kind that a descriptor describes, with drift policies, adoption and deletion. Adding a resource kind needs no Go code.
  - title: "v0.1: proven on a real API"
    status: done
    when: December 2026
    text: The Cloudflare R2 descriptor ran against the real API through three release candidates. The descriptor needed no change, and the five controller bugs the run found were fixed before the v0.1.0 tag.
  - title: "v0.2: Cloudflare DNS and Secrets Store"
    status: done
    when: December 2026
    text: |
      DNS records with the proxy toggle, the TTL and a comment ran against the real API. The run showed that Cloudflare normalizes targets and addresses, and ignores a TTL on a proxied record: the CRD now refuses the forms that would drift forever.

      Secrets Store secrets take their value from a Kubernetes Secret whose owner allows the export, and kbridge sends a new value when the Secret changes. The value never appears in the resource, the status or the logs.

      With kro, an `IngressDNS` type keeps a record on the host of an existing Ingress, and a `WorkerSecret` type publishes a secret for Workers. kbridge also runs from a workstation against a cluster, for tests.
  - title: "v0.3: test a provider without Go"
    status: done
    when: December 2026
    text: |
      A provider author describes test cases in YAML next to the descriptor: the spec, the HTTP calls expected and the responses to give, and the result to reach. `kbridge test` runs them through the real engine, so they check paths, headers, encodings and signatures as well as the expressions. Writing a provider needs no Go at all.
  - title: "v0.4: UniFi DNS and self-hosted APIs"
    status: done
    when: December 2026
    text: |
      UniFi DNS records ran against a real UDM Pro on Network 11.1.61: a record created, updated, reverted after a change in the UniFi interface, and deleted.

      The `ProviderConfig` gives the address of a self-hosted API, so a gateway needs no image rebuild, and it can accept a self-signed certificate on a network you trust. kbridge records an event for each action on the external object: created, updated, adopted, deleted or orphaned.

      The code and every comment were reviewed: dead code removed, duplicates factored, comments rewritten as short reasons.
  - title: "v0.5: UniFi networks and firewall"
    status: done
    when: December 2026
    text: |
      VLANs with their DHCP service, firewall zones, firewall policies and lists of addresses or ports ran against the same UDM Pro: created, updated, reverted after a change, and deleted. A policy names its zones, networks and lists, and kbridge translates the names into the identifiers that UniFi assigns.

      UniFi replaces a whole object on update, so kbridge reads it first and sends back the settings the spec does not hold. Each resource chooses to reapply a change made on the gateway, or only to report it.
  - title: "v0.6: Proxmox VE virtual machines"
    status: done
    when: December 2026
    text: |
      A step can wait for the task that a Proxmox call starts, and fails with the exit status of the task. The Proxmox provider takes its address from the `ProviderConfig`.

      The virtual machine descriptor creates a guest from an ISO or a cloud image, sets its CPU, memory, disk, network and cloud-init values, and starts or stops it as the spec says. It ran against a real Proxmox VE 9.2 node for a guest with an ISO: created, updated, reverted after a change, and deleted.

      The site and the docs open each provider with the Secret and the `ProviderConfig` to create.
  - title: "v0.7: Proxmox VE cluster"
    status: now
    text: |
      Cloud images and cloud-init run against a real node, and so does the storage descriptor. LXC containers and guests cloned from a template follow, then backup jobs, resource pools and the HA rules of Proxmox VE 9.

      SDN zones, VNets and subnets come last, applied once kbridge has changed them.
  - title: "v0.8: Cloudflare zones and rulesets"
    status: next
    text: |
      Zone settings, such as the SSL mode, Always Use HTTPS and the minimum TLS version. A zone has them from the start, so kbridge learns to manage resources that it configures but never creates or deletes.

      Cache rules, redirect rules, WAF custom rules and rate limiting rules, all through the rulesets API. kbridge manages each rule on its own, by its identifier, and never rewrites a whole ruleset: rules added in the dashboard or by another tool stay untouched.
  - title: "v0.9: observable"
    status: later
    text: |
      Metrics that answer the questions of an operator: how many resources are ready and synced, by kind; how many syncs fail, and why, such as `CredentialsError`, `SecretError` or `APIError`; how often an API rate limits kbridge.

      Prometheus alerting rules ship as a `PrometheusRule`: drift left unfixed, syncs failing for several minutes, invalid credentials, a rising API error rate. A Grafana dashboard shows the same, and a `ServiceMonitor` lets the Prometheus Operator scrape kbridge.
  - title: "v0.10: easy to install"
    status: later
    text: |
      A Helm chart for kbridge, with the image, the pull secret, the enabled resources, the Pod Identity or IRSA role, and the `ServiceMonitor` and alerting rules as values. The S3 descriptor runs against AWS on an EKS cluster installed with it.

      Descriptors load from a ConfigMap, so adding one no longer means rebuilding the image.
  - title: "v0.11: richer engine"
    status: later
    text: |
      Sensitive values that an API returns, such as a tunnel token, a new access key or a secret of AWS Secrets Manager, go to a Kubernetes Secret that kbridge keeps up to date. Reads by list follow pagination, which today stops at 200 objects, and OAuth2 client credentials join the authentication types.
  - title: "v0.12: Cloudflare Zero Trust and Workers"
    status: later
    text: |
      Cloudflare Tunnels, with their token in a Secret for `cloudflared`, and the Access applications and policies that protect what they expose. Workers KV namespaces, and the routes and custom domains that send traffic to a Worker.

      The Worker code and its bindings stay with Wrangler and the CI that builds them. kbridge exposes the IDs that the bindings need.
  - title: "v0.13: composable"
    status: later
    text: |
      Descriptors declare their outputs: the API values to expose, such as identifiers, endpoints or dates, each with its type. They sit in the status apart from the fields that drift detection compares, so exposing a value never makes it drift. The generated CRD types them, and `status.atProvider` takes the schema of the spec, so that kro can type-check the expressions that read them.

      The kro examples run on a real cluster, from an Ingress that keeps its DNS records to a VLAN with its firewall policies and a node for a Kubernetes cluster.
  - title: "v1.0: stable API"
    status: later
    text: The descriptor format is frozen. The CRDs move to `v1`, with an upgrade path from `v1alpha1` and compatibility guarantees.
---

The plan changes as the real APIs teach us things. Suggestions go in the [issues](https://github.com/tommy31/kbridge/issues).
