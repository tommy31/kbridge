#!/bin/sh
# Prints the release note of a tag: the image and the chart to install, then the commits since the previous release.
#
# Usage: GITHUB_REPOSITORY=<owner>/<name> sh .github/release-notes.sh <tag>
#
# A release (v1.2.3) is compared with the previous release, so it also lists what its
# pre-releases shipped; a pre-release (v1.2.3-RC1) is compared with the previous tag.
set -eu

tag="${1:?usage: release-notes.sh <tag>}"
repository="${GITHUB_REPOSITORY:?set GITHUB_REPOSITORY to <owner>/<name>}"
here="$(dirname "$0")"

git rev-parse --quiet --verify "refs/tags/$tag^{commit}" > /dev/null || {
	echo "tag $tag does not exist" >&2
	exit 1
}
# A shallow clone has no previous tag to compare with, and would give a note of one commit.
[ "$(git rev-parse --is-shallow-repository)" = "false" ] || {
	echo "the clone is shallow: fetch the whole history and its tags first" >&2
	exit 1
}

case "$tag" in
	*-*) previous="$(git describe --tags --abbrev=0 "$tag^" 2> /dev/null || true)" ;;
	*) previous="$(git describe --tags --abbrev=0 --exclude '*-*' "$tag^" 2> /dev/null || true)" ;;
esac
# The first release has no previous tag: its note covers the whole history.
range="$tag"
[ -z "$previous" ] || range="$previous..$tag"

printf 'Image: `ghcr.io/%s:%s`\n\n' "$repository" "${tag#v}"
printf 'Chart: `oci://ghcr.io/%s/charts/%s`, version `%s`\n\n' "${repository%%/*}" "${repository#*/}" "${tag#v}"
git log --no-merges --format='%h%x09%s' "$range" | awk -f "$here/release-notes.awk"
[ -z "$previous" ] || printf '**Full changelog**: https://github.com/%s/compare/%s...%s\n' "$repository" "$previous" "$tag"
