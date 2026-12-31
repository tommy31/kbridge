#!/bin/sh
# Creates the two Secrets of the example. Each value is typed without echo and reaches kubectl on its standard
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

# The API key of HolyArrs, in the namespace of the controller.
ask "HolyArrs API key" | kubectl -n kbridge create secret generic holyarrs-api-key --from-file=value=/dev/stdin

# The keys that the resources send to HolyArrs, in their own namespace.
for key in prowlarr-api-key plex-token radarr-api-key sonarr-api-key; do
  printf '%s=%s\n' "$key" "$(ask "$key")"
done | kubectl -n media create secret generic media-keys --from-env-file=/dev/stdin
kubectl -n media annotate secret media-keys kbridge.io/allow-export=true
