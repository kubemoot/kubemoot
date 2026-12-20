#!/usr/bin/env bash
# Build the CLI tools the code-sandbox image carries for reader mode, statically linked and pinned by
# code-sandbox/tools/go.sum: kubectl (k8s.io/kubectl), jq (gojq, installed as jq) and ht (httpie-go,
# an HTTP client), and a static curl (stunnel/static-curl) pinned by the archive sha256 in
# code-sandbox/tools/curl.pin, verified before it is extracted. The Go buildpack is not used: the image packages these files like the server
# binary, so the tools are the files the tests ran beside.
#
# Usage: .github/scripts/build-sandbox-tools.sh [--goarch amd64|arm64|host] DEST_DIR   (run from the repository root)
# Env: GO_BUILD_STATIC (the go-build-static.sh next to this script), CURL_PIN_FILE (the pin file),
#      CURL_FETCH (a command run as "$CURL_FETCH URL OUTPUT_FILE" to download; default: curl over https)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

die() { echo "build-sandbox-tools: $*" >&2; exit 2; }

# tool NAME PACKAGE: the tools this builds, as "name package" lines.
tools() {
  printf '%s\n' \
    "kubectl ./kubectl" \
    "jq github.com/itchyny/gojq/cmd/gojq" \
    "ht github.com/nojima/httpie-go/cmd/ht"
}

# host_arch: the Go arch name of the machine this runs on.
host_arch() {
  case "$(uname -m)" in
    x86_64 | amd64) echo amd64 ;;
    aarch64 | arm64) echo arm64 ;;
    *) die "unsupported host architecture $(uname -m)" ;;
  esac
}

# fetch URL OUTPUT: download one file, over https only.
fetch() {
  if [ -n "${CURL_FETCH:-}" ]; then
    "$CURL_FETCH" "$1" "$2"
  else
    curl --proto '=https' --tlsv1.2 -fsSL -o "$2" "$1"
  fi
}

# install_curl GOARCH DEST: the pinned static curl as DEST/curl. The archive's sha256 must equal the
# pin before anything is extracted; a mismatch or a missing pin writes nothing to DEST.
install_curl() {
  local goarch="$1" dest="$2" pin url sum got tmp
  [ "$goarch" != host ] || goarch="$(host_arch)"
  pin="${CURL_PIN_FILE:-${here}/../../code-sandbox/tools/curl.pin}"
  [ -f "$pin" ] || die "no curl pin file ${pin}"
  read -r url sum < <(awk -v a="$goarch" '$1 == a { print $2, $3 }' "$pin") || true
  [ -n "${url:-}" ] && [[ "${sum:-}" =~ ^[0-9a-f]{64}$ ]] || die "no valid curl pin for ${goarch} in ${pin}"
  tmp="$(mktemp -d)"
  fetch "$url" "${tmp}/curl.tar.xz" || { rm -rf "$tmp"; die "cannot download ${url}"; }
  got="$(sha256sum "${tmp}/curl.tar.xz" | awk '{print $1}')"
  if [ "$got" != "$sum" ]; then
    rm -rf "$tmp"; die "curl archive checksum mismatch for ${goarch}: pinned ${sum}, got ${got}"
  fi
  mkdir "${tmp}/x"
  tar -xJf "${tmp}/curl.tar.xz" -C "${tmp}/x" curl || { rm -rf "$tmp"; die "cannot extract curl from the archive"; }
  install -m 0755 "${tmp}/x/curl" "${dest}/curl"
  rm -rf "$tmp"
}

main() {
  local goarch=amd64
  if [ "${1:-}" = "--goarch" ]; then
    goarch="${2:-}"; [ -n "$goarch" ] || die "--goarch needs a value"; shift 2
  fi
  [ $# -eq 1 ] || die "usage: build-sandbox-tools.sh [--goarch amd64|arm64|host] DEST_DIR"
  local dest build name package
  dest="$(mkdir -p "$1" && cd "$1" && pwd)"
  build="${GO_BUILD_STATIC:-${here}/go-build-static.sh}"
  [ -f "${here}/../../code-sandbox/tools/go.mod" ] || die "no code-sandbox/tools module in the repository"
  install_curl "$goarch" "$dest"
  while read -r name package; do
    (cd "${here}/../../code-sandbox/tools" && "$build" --goarch "$goarch" "${dest}/${name}" "$package")
    chmod 0755 "${dest}/${name}"
  done < <(tools)
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
