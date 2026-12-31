#!/bin/bash
# Stores the secrets of the setup. It needs bash, whose read can hide what is typed. Each value reaches kubectl on its standard input, which keeps it out of the shell history and of the process list.
set -eu

kubectl create namespace media --dry-run=client -o yaml | kubectl apply -f -

# The API key of Radarr goes in the controller namespace, under the Secret that the ProviderConfig names.
printf 'API key of Radarr: ' >&2
read -rs RADARR_KEY
printf '%s' "$RADARR_KEY" | kubectl -n kbridge create secret generic radarr-api-key --from-file=value=/dev/stdin
unset RADARR_KEY

# The secrets that Radarr itself must hold go next to the resources that name them.
# kbridge sends a value to Radarr only from a Secret that carries kbridge.io/allow-export.
printf '\nPassword of qBittorrent: ' >&2
read -rs QBITTORRENT_PASSWORD
printf '%s' "$QBITTORRENT_PASSWORD" | kubectl -n media create secret generic qbittorrent --from-file=password=/dev/stdin
unset QBITTORRENT_PASSWORD

printf '\nAPI key of the indexer: ' >&2
read -rs INDEXER_KEY
printf '%s' "$INDEXER_KEY" | kubectl -n media create secret generic indexer --from-file=apiKey=/dev/stdin
unset INDEXER_KEY

kubectl -n media annotate secret qbittorrent indexer kbridge.io/allow-export=true
