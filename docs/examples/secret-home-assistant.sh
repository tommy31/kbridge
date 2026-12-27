# The long-lived token goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs HA_TOKEN
printf '%s' "$HA_TOKEN" | kubectl -n kbridge create secret generic home-assistant-token --from-file=token=/dev/stdin
unset HA_TOKEN
