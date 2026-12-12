# The Secret holds the whole Authorization header, which kbridge sends as it is.
read -rs PVE_SECRET
printf 'PVEAPIToken=kbridge@pve!kbridge=%s' "$PVE_SECRET" | kubectl -n kbridge create secret generic proxmox-token --from-file=value=/dev/stdin
unset PVE_SECRET
