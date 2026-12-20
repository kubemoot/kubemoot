#!/usr/bin/env bash
# Build the CLI tools the code-sandbox image carries for reader mode, statically linked and pinned by
# code-sandbox/tools/go.sum: kubectl (k8s.io/kubectl), jq (gojq, installed as jq) and ht (httpie-go,
# an HTTP client), and a static curl (stunnel/static-curl) pinned by the archive sha256 in
# code-sandbox/tools/curl.pin, verified before it is extracted. The Go buildpack is not used: the image packages these files like the server
# binary, so the tools are the files the tests ran beside.
#
# Usage: .github/scripts/build-sandbox-tools.sh [--goarch amd64|arm64|host] DEST_DIR   (run from the repository root)
# Env: GO_BUILD_STATIC (the go-build-static.sh next to this script). Test seams, honored only with
#      BUILD_SANDBOX_TOOLS_TEST=1: CURL_PIN_FILE (the pin file) and CURL_FETCH (a command run as
#      "$CURL_FETCH URL OUTPUT_FILE" in place of the https download).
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

# fetch URL OUTPUT: download one file, over https only (redirects included), with bounded retries and time.
fetch() {
  if [ "${BUILD_SANDBOX_TOOLS_TEST:-}" = 1 ] && [ -n "${CURL_FETCH:-}" ]; then
    "$CURL_FETCH" "$1" "$2"
  else
    curl --proto '=https' --proto-redir '=https' --tlsv1.2 --retry 3 --connect-timeout 20 --max-time 300 \
      -fsSL -o "$2" "$1"
  fi
}

# pin_for GOARCH PINFILE: prints "VERSION SHA256" for the arch, or dies with one of two distinct errors.
pin_for() {
  local goarch="$1" pin="$2" line version sum
  line="$(awk -v a="$goarch" '$1 == a' "$pin")"
  [ -n "$line" ] || die "no curl pin for ${goarch} in ${pin}"
  read -r _ version sum extra <<< "$line"
  [ -n "${version:-}" ] && [ -n "${sum:-}" ] && [ -z "${extra:-}" ] &&
    [[ "$version" =~ ^[0-9][0-9A-Za-z._-]*$ ]] && [[ "$sum" =~ ^[0-9a-f]{64}$ ]] ||
    die "malformed curl pin for ${goarch} in ${pin}: want GOARCH VERSION SHA256 (64 lowercase hex digits)"
  echo "$version $sum"
}

# curl_url GOARCH VERSION: the one URL template of the stunnel/static-curl musl build.
curl_url() {
  local arch
  case "$1" in
    amd64) arch=x86_64 ;;
    arm64) arch=aarch64 ;;
    *) die "no curl build for architecture $1 (want amd64, arm64 or host)" ;;
  esac
  echo "https://github.com/stunnel/static-curl/releases/download/$2/curl-linux-${arch}-musl-$2.tar.xz"
}

tmp=""

# install_curl GOARCH DEST: the pinned static curl as DEST/curl. The archive's sha256 must equal the
# pin before anything is extracted; any failure writes nothing to DEST.
install_curl() {
  local goarch="$1" dest="$2" pin version sum got url archive
  [ "$goarch" != host ] || goarch="$(host_arch)"
  pin="${here}/../../code-sandbox/tools/curl.pin"
  # CURL_PIN_FILE and CURL_FETCH are test seams: they count only when BUILD_SANDBOX_TOOLS_TEST=1.
  if [ "${BUILD_SANDBOX_TOOLS_TEST:-}" = 1 ] && [ -n "${CURL_PIN_FILE:-}" ]; then pin="$CURL_PIN_FILE"; fi
  command -v xz > /dev/null || die "xz is required to unpack the curl archive"
  [ -f "$pin" ] || die "no curl pin file ${pin}"
  read -r version sum <<< "$(pin_for "$goarch" "$pin")"
  url="$(curl_url "$goarch" "$version")"
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  archive="${tmp}/curl.tar.xz"
  fetch "$url" "$archive" || die "cannot download ${url}"
  got="$(sha256sum "$archive" | awk '{print $1}')"
  [ "$got" = "$sum" ] || die "curl archive checksum mismatch for ${goarch}: pinned ${sum}, got ${got}"
  mkdir "${tmp}/x"
  tar --no-same-owner -xJf "$archive" -C "${tmp}/x" curl || die "cannot extract curl from the archive"
  { [ -f "${tmp}/x/curl" ] && [ ! -L "${tmp}/x/curl" ]; } || die "the archive's curl is not a regular file"
  install -m 0755 "${tmp}/x/curl" "${dest}/curl"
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
  # curl runs first on purpose: a bad pin or download fails before the slower Go builds start.
  install_curl "$goarch" "$dest"
  while read -r name package; do
    (cd "${here}/../../code-sandbox/tools" && "$build" --goarch "$goarch" "${dest}/${name}" "$package")
    chmod 0755 "${dest}/${name}"
  done < <(tools)
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
