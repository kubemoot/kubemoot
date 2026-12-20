#!/usr/bin/env bash
# Build the CLI tools the code-sandbox image carries for reader mode, statically linked and pinned by
# code-sandbox/tools/go.sum: kubectl (k8s.io/kubectl), jq (gojq, installed as jq) and ht (httpie-go,
# an HTTP client). The Go buildpack is not used: the image packages these files like the server
# binary, so the tools are the files the tests ran beside.
#
# Usage: .github/scripts/build-sandbox-tools.sh [--goarch amd64|arm64|host] DEST_DIR   (run from the repository root)
# Env: GO_BUILD_STATIC (the go-build-static.sh next to this script)
set -euo pipefail

die() { echo "build-sandbox-tools: $*" >&2; exit 2; }

# tool NAME PACKAGE: the tools this builds, as "name package" lines.
tools() {
  printf '%s\n' \
    "kubectl ./kubectl" \
    "jq github.com/itchyny/gojq/cmd/gojq" \
    "ht github.com/nojima/httpie-go/cmd/ht"
}

main() {
  local goarch=amd64
  if [ "${1:-}" = "--goarch" ]; then
    goarch="${2:-}"; [ -n "$goarch" ] || die "--goarch needs a value"; shift 2
  fi
  [ $# -eq 1 ] || die "usage: build-sandbox-tools.sh [--goarch amd64|arm64|host] DEST_DIR"
  local dest here build name package
  dest="$(mkdir -p "$1" && cd "$1" && pwd)"
  here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  build="${GO_BUILD_STATIC:-${here}/go-build-static.sh}"
  [ -f "${here}/../../code-sandbox/tools/go.mod" ] || die "no code-sandbox/tools module in the repository"
  while read -r name package; do
    (cd "${here}/../../code-sandbox/tools" && "$build" --goarch "$goarch" "${dest}/${name}" "$package")
    chmod 0755 "${dest}/${name}"
  done < <(tools)
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
