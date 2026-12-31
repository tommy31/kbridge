#!/bin/sh
# Creates the three Secrets of the example. Each value is typed without echo and reaches kubectl on its standard
# input, never on a command line or in a file.
set -eu

command -v kubectl >/dev/null || { echo "kubectl is required" >&2; exit 1; }

# Ask for one value without echoing it, and print it on the standard output.
ask() {
  printf '%s: ' "$1" >&2
  stty -echo
  IFS= read -r value
  stty echo
  printf '\n' >&2
  printf '%s' "$value"
}

# The API key of Sonarr, in the namespace of the controller. It is the value of SONARR__AUTH__APIKEY, the
# environment variable that gives an empty Sonarr a key known before its first start.
ask "Sonarr API key" | kubectl -n kbridge create secret generic sonarr-api-key --from-file=value=/dev/stdin

# The token that reads the TRaSH Guides on GitHub, in the namespace of the controller. It needs no permission.
ask "GitHub token" | kubectl -n kbridge create secret generic github-token --from-file=token=/dev/stdin

# The key that the indexer sends to Prowlarr, in the namespace of the resources.
ask "Prowlarr API key" | kubectl -n media create secret generic media-keys --from-file=prowlarr-api-key=/dev/stdin
kubectl -n media annotate secret media-keys kbridge.io/allow-export=true
