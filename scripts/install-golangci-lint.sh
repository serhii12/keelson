#!/usr/bin/env bash
# Usage: scripts/install-golangci-lint.sh VERSION DIR
#
# Installs golangci-lint VERSION (for example v2.16.0) into DIR. It takes the
# release binary when scripts/golangci-lint.sha256 pins its checksum for this
# OS and CPU, because building from source takes about a minute. Any other
# platform, or a version with no pinned checksum, falls back to go install.
set -euo pipefail

version="${1:?usage: install-golangci-lint.sh VERSION DIR}"
dir="${2:?usage: install-golangci-lint.sh VERSION DIR}"
v="${version#v}"

os="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) arch="" ;;
esac
name="golangci-lint-$v-$os-$arch"
sums="$(dirname "$0")/golangci-lint.sha256"
want="$(awk -v f="$name.tar.gz" '$2 == f { print $1 }' "$sums" 2>/dev/null || true)"

if [ -z "$arch" ] || [ -z "$want" ]; then
  echo "install-golangci-lint: no pinned binary for $name, building it with go install" >&2
  GOBIN="$dir" go install "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$version"
  exit 0
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/lint.tgz" "https://github.com/golangci/golangci-lint/releases/download/$version/$name.tar.gz"
if command -v sha256sum >/dev/null; then
  got="$(sha256sum "$tmp/lint.tgz" | cut -d' ' -f1)"
else
  got="$(shasum -a 256 "$tmp/lint.tgz" | cut -d' ' -f1)"
fi
if [ "$got" != "$want" ]; then
  echo "install-golangci-lint: checksum mismatch for $name.tar.gz: got $got, want $want" >&2
  exit 1
fi
tar -xzf "$tmp/lint.tgz" -C "$tmp" "$name/golangci-lint"
mkdir -p "$dir"
install -m 0755 "$tmp/$name/golangci-lint" "$dir/golangci-lint"
