# The API key goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs TRUENAS_KEY
printf '%s' "$TRUENAS_KEY" | kubectl -n kbridge create secret generic truenas-api-key --from-file=token=/dev/stdin
unset TRUENAS_KEY
