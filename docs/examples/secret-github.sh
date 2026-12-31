# The token goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs GITHUB_TOKEN
printf '%s' "$GITHUB_TOKEN" | kubectl -n kbridge create secret generic github-token --from-file=token=/dev/stdin
unset GITHUB_TOKEN
