# The API key goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs UNIFI_KEY
printf '%s' "$UNIFI_KEY" | kubectl -n kbridge create secret generic unifi-api-key --from-file=value=/dev/stdin
unset UNIFI_KEY
