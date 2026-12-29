#!/bin/sh
# Builds the site with a pinned Hugo, so that no build setting of the Cloudflare dashboard decides the version.
set -eu

HUGO_VERSION=0.166.0
SHA256_LINUX_AMD64=0e39b901e3f919f1daae05c8ff64f0c14c8a348ef46886d63f8e6d1bb2653885
SHA256_LINUX_ARM64=4b282afd8181e5ed182f50f293fc24dd6c42bfa569e555d53bfbc5ee6a1b2982

root=$(cd "$(dirname "$0")/.." && pwd)

# Only Linux builds, such as those of the CI, download Hugo: a workstation uses its own, which hugo.toml checks.
if [ "$(uname -s)" = Linux ]; then
  case "$(uname -m)" in
    x86_64) arch=amd64 sha256=$SHA256_LINUX_AMD64 ;;
    aarch64 | arm64) arch=arm64 sha256=$SHA256_LINUX_ARM64 ;;
    *) echo "build.sh: no pinned Hugo for $(uname -m)" >&2; exit 1 ;;
  esac
  dir="$root/site/.cache/hugo-$HUGO_VERSION"
  if [ ! -x "$dir/hugo" ]; then
    archive="hugo_extended_${HUGO_VERSION}_linux-${arch}.tar.gz"
    tmp=$(mktemp -d)
    curl -fsSL --retry 3 --max-time 120 -o "$tmp/$archive" \
      "https://github.com/gohugoio/hugo/releases/download/v${HUGO_VERSION}/${archive}"
    echo "$sha256  $tmp/$archive" | sha256sum -c - >&2
    mkdir -p "$dir"
    tar -xzf "$tmp/$archive" -C "$dir" hugo
  fi
  PATH="$dir:$PATH"
fi

hugo version >&2
exec hugo --source "$root/site" --minify --gc "$@"
