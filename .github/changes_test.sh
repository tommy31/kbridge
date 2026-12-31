#!/bin/sh
# Tests changes.sh on fixed lists of paths: what each kind of change makes the CI check.
#
# Usage: sh .github/changes_test.sh
set -eu

here="$(dirname "$0")"
failed=0

# check <name> <paths> <expected output> compares what the paths make the CI check with the expected answer.
check() {
	got="$(printf '%s' "$2" | sh "$here/changes.sh")"
	if [ "$got" = "$3" ]; then
		echo "ok   $1"
		return
	fi
	echo "FAIL $1"
	echo "--- expected"
	echo "$3"
	echo "--- got"
	echo "$got"
	failed=1
}

check "a change of the site alone leaves the Go checks out" \
"site/layouts/home.html
site/assets/css/main.css
wrangler.jsonc
" \
"code=false
site=true"

check "a change of the Go code alone leaves the site out" \
"internal/controller/reconciler.go
cmd/kbridge/main.go
go.mod
charts/kbridge/values.yaml
" \
"code=true
site=false"

check "the documentation and the descriptors are checked on both sides" \
"docs/radarr.md
" \
"code=true
site=true"

check "a descriptor is checked on both sides" \
"providers/unifi/network.yaml
" \
"code=true
site=true"

check "a change of the CI itself checks everything" \
".github/workflows/ci.yml
" \
"code=true
site=true"

check "one path of the code is enough to run the Go checks" \
"site/hugo.toml
internal/engine/engine.go
" \
"code=true
site=true"

check "no known path checks everything" \
"" \
"code=true
site=true"

exit "$failed"
