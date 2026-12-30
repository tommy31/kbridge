# The API key goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs RADARR_KEY
printf '%s' "$RADARR_KEY" | kubectl -n kbridge create secret generic radarr-api-key --from-file=value=/dev/stdin
unset RADARR_KEY
