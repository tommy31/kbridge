#!/bin/sh
# Copies the configuration of one Sonarr to another. Discovery only reads the source.
set -eu

# The source is read into its own namespace, which no ProviderConfig of the target allows.
kbridge discover --descriptors providers --namespace kbridge \
  --provider-config sonarr-source --target-namespace sonarr-copy > discovered.yaml

# The resources are rewritten for the target, then read before they are applied.
yq --from-file docs/examples/sonarr-copy/copy.yq discovered.yaml > sonarr.yaml
grep -c '^kind:' sonarr.yaml

kubectl apply -f sonarr.yaml
