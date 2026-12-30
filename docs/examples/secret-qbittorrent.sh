# The API key goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs QBITTORRENT_KEY
printf '%s' "$QBITTORRENT_KEY" | kubectl -n kbridge create secret generic qbittorrent-api-key --from-file=token=/dev/stdin
unset QBITTORRENT_KEY
