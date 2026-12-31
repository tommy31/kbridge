#!/bin/sh
# Reads the paths that a change touches, one per line, and prints what the CI must check: code=<bool>, docs=<bool> and site=<bool>.
# A path that only the site uses leaves the Go checks out, a page of the documentation runs only the tests that read it,
# and a path that the site never reads leaves the site out.
#
# Usage: git diff --name-only <base> HEAD | sh .github/changes.sh
set -eu

code=false
docs=false
site=false
seen=false
while IFS= read -r path; do
	[ -n "$path" ] || continue
	seen=true
	case "$path" in
	# Only the site reads these.
	site/* | wrangler.jsonc) site=true ;;
	# The site shows the documentation, and a few Go tests compare its pages with the examples.
	docs/* | README.md) docs=true site=true ;;
	# The site shows the descriptors, which the Go tests check too; the CI files decide every check.
	providers/* | .github/* | Makefile) code=true site=true ;;
	*) code=true ;;
	esac
done

# A change without a known path is checked in full.
if [ "$seen" = false ]; then
	code=true site=true
fi
# The code checks already run the tests of the documentation.
if [ "$code" = true ]; then
	docs=false
fi
echo "code=$code"
echo "docs=$docs"
echo "site=$site"
