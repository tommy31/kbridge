#!/bin/sh
# Copies the configuration of one Radarr to another. Discovery only reads the source.
set -eu

# The source is read into its own namespace, which no ProviderConfig of the target allows.
kbridge discover --descriptors providers --namespace kbridge \
  --provider-config radarr-source --target-namespace radarr-copy > discovered.yaml

# The resources are rewritten for the target, then read before they are applied.
yq --from-file docs/examples/radarr-copy/copy.yq discovered.yaml > radarr.yaml
grep -c '^kind:' radarr.yaml

kubectl apply -f radarr.yaml
