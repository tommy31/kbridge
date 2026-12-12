# The token goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs CF_TOKEN
printf '%s' "$CF_TOKEN" | kubectl -n kbridge create secret generic cloudflare-token --from-file=token=/dev/stdin
unset CF_TOKEN
