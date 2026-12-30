# The API key goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs SONARR_KEY
printf '%s' "$SONARR_KEY" | kubectl -n kbridge create secret generic sonarr-api-key --from-file=value=/dev/stdin
unset SONARR_KEY
