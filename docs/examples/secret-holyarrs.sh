# The API key goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs HOLYARRS_KEY
printf '%s' "$HOLYARRS_KEY" | kubectl -n kbridge create secret generic holyarrs-api-key --from-file=value=/dev/stdin
unset HOLYARRS_KEY
