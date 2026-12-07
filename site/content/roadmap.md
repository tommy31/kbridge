---
title: Roadmap
layout: roadmap
headline: Where kbridge is going.
# Milestones, oldest first. status is done, now, next or later; when is optional free text;
# text is Markdown.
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
    status: now
    text: |
      A provider author describes test cases in YAML next to the descriptor: the spec, the HTTP calls expected and the responses to give, and the result to reach. `kbridge test` runs them through the real engine, so they check paths, headers, encodings and signatures as well as the expressions. Writing a provider then needs no Go at all.
  - title: "v0.4: Cloudflare zones and rules"
    status: next
    text: |
      Zone settings, such as the SSL mode, Always Use HTTPS and the minimum TLS version. A zone has them from the start, so kbridge learns to manage resources that it configures but never creates or deletes.

      Cache rules decide what Cloudflare caches and for how long, by host or path, with their edge and browser TTLs. Redirect rules follow the same model.
  - title: "v0.5: easy to install"
    status: later
    text: |
      A Helm chart for kbridge, with the image, the pull secret, the enabled resources and the Pod Identity or IRSA role as values. The S3 descriptor runs against AWS on an EKS cluster installed with it.

      Descriptors load from a ConfigMap, so adding one no longer means rebuilding the image. The `ProviderConfig` sets the API address, so a self-hosted API such as Proxmox VE needs no rebuild either, and its descriptor runs against a real cluster.
  - title: "v0.6: composable"
    status: later
    text: |
      Descriptors declare their outputs: the API values to expose, such as identifiers, endpoints or dates, each with its type. They sit in the status apart from the fields that drift detection compares, so exposing a value never makes it drift. The generated CRD types them, and `status.atProvider` takes the schema of the spec, so that kro can type-check the expressions that read them.

      The kro example runs on a real cluster.
  - title: "v0.7: Cloudflare Workers and KV"
    status: later
    text: |
      Workers KV namespaces, and the routes and custom domains that send traffic to a Worker. Cron triggers follow, configured like the zone settings.

      The Worker code and its bindings stay with Wrangler and the CI that builds them. kbridge exposes the namespace ID that a KV binding needs.
  - title: "v0.8: richer APIs"
    status: later
    text: Sensitive values that an API returns, such as a new access key or a secret of AWS Secrets Manager, go to a Kubernetes Secret that kbridge keeps up to date. Reads by list follow pagination, and OAuth2 client credentials join the authentication types.
  - title: "v1.0: stable API"
    status: later
    text: The descriptor format is frozen. The CRDs move to `v1`, with an upgrade path from `v1alpha1` and compatibility guarantees.
---

The plan changes as the real APIs teach us things. Suggestions go in the [issues](https://github.com/tommy31/kbridge/issues).
