#!/bin/sh
set -eu

repo=${PYRA_REPO:-chasedputnam/pyra}
version=${PYRA_VERSION:-latest}
install_dir=${PYRA_INSTALL_DIR:-"$HOME/.local/bin"}
base_url=${PYRA_BASE_URL:-}
target_override=${PYRA_TARGET:-}

fail() { echo "pyra installer: $*" >&2; exit 1; }

fetch() {
  source=$1
  destination=$2
  case "$source" in
    file://*) cp "${source#file://}" "$destination" ;;
    http://*|https://*)
      command -v curl >/dev/null 2>&1 || fail "curl is required"
      curl --fail --silent --show-error --location --proto '=https' --tlsv1.2 "$source" -o "$destination"
      ;;
    *) cp "$source" "$destination" ;;
  esac
}

if [ "$version" = latest ]; then
  [ -z "$base_url" ] || fail "PYRA_VERSION must be explicit with PYRA_BASE_URL"
  command -v curl >/dev/null 2>&1 || fail "curl is required to resolve the latest version"
  version=$(curl --fail --silent --show-error --location \
    --proto '=https' --tlsv1.2 \
    -H 'Accept: application/vnd.github+json' \
    "https://api.github.com/repos/$repo/releases/latest" \
    | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' \
    | head -n 1)
  [ -n "$version" ] || fail "could not determine latest release"
fi
case "$version" in v*) ;; *) version="v$version" ;; esac

if [ -n "$target_override" ]; then
  target=$target_override
else
  os=$(uname -s)
  arch=$(uname -m)
  case "$os:$arch" in
    Linux:x86_64|Linux:amd64) target=linux-amd64 ;;
    Linux:aarch64|Linux:arm64) target=linux-arm64 ;;
    Darwin:x86_64|Darwin:amd64) target=darwin-amd64 ;;
    Darwin:arm64|Darwin:aarch64) target=darwin-arm64 ;;
    *) fail "unsupported platform: $os $arch" ;;
  esac
fi
case "$target" in
  linux-amd64|linux-arm64|darwin-amd64|darwin-arm64) ;;
  *) fail "unsupported Unix target: $target" ;;
esac

asset="pyra-$target"
if [ -n "$base_url" ]; then
  case "$base_url" in */) release_base=${base_url%/} ;; *) release_base=$base_url ;; esac
else
  release_base="https://github.com/$repo/releases/download/$version"
fi

tmp_dir=$(mktemp -d "${TMPDIR:-/tmp}/pyra-install.XXXXXX")
cleanup() { rm -rf "$tmp_dir"; }
trap cleanup EXIT HUP INT TERM

fetch "$release_base/$asset" "$tmp_dir/$asset"
[ -s "$tmp_dir/$asset" ] || fail "downloaded asset is empty: $asset"
chmod 755 "$tmp_dir/$asset"

mkdir -p "$install_dir"
install_tmp=$(mktemp "$install_dir/.pyra.install.XXXXXX")
cp "$tmp_dir/$asset" "$install_tmp"
chmod 755 "$install_tmp"
# The temporary file is on the destination filesystem, so rename is atomic.
mv -f "$install_tmp" "$install_dir/pyra"

echo "installed pyra $version for $target to $install_dir/pyra"
