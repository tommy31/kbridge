#!/bin/sh
# Tests release-notes.awk on fixed commits: sections, their order, scopes and what is left out.
#
# Usage: sh .github/release-notes_test.sh
set -eu

here="$(dirname "$0")"
failed=0

# check <name> <commits> <expected note> compares the note of the commits with the expected one.
check() {
	got="$(printf '%s' "$2" | awk -f "$here/release-notes.awk")"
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

tab="$(printf '\t')"

check "sections come in a fixed order, whatever the order of the commits" \
"a1${tab}docs: explain discovery
a2${tab}fix(unifi): no return traffic
a3${tab}chore(deps): bump cel-go from 0.33.4 to 0.33.5
a4${tab}feat(proxmox): clone a virtual machine
a5${tab}perf: read only unmanaged objects
a6${tab}feat!: rename the external-name annotation
a7${tab}feat: discover existing objects
" \
"## Breaking changes

- rename the external-name annotation (a6)

## Features

- **proxmox**: clone a virtual machine (a4)
- discover existing objects (a7)

## Fixes

- **unifi**: no return traffic (a2)

## Performance

- read only unmanaged objects (a5)

## Documentation

- explain discovery (a1)

## Dependencies

- bump cel-go from 0.33.4 to 0.33.5 (a3)"

check "a breaking change with a scope keeps its scope" \
"b1${tab}fix(api)!: drop the v1alpha1 field
" \
"## Breaking changes

- **api**: drop the v1alpha1 field (b1)"

check "commits that change nothing for a user are left out" \
"c1${tab}chore: tidy the Makefile
c2${tab}ci: pin an action
c3${tab}refactor: split the engine
c4${tab}test: cover the wait step
c5${tab}style: gofmt
c6${tab}Merge branch 'main' into feat/x
" \
"No change that a user can see."

check "no commit gives the same note as no visible change" "" "No change that a user can see."

exit "$failed"
