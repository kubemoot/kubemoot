#!/usr/bin/env bash
# Build the statically linked Linux binary a Go image packages (amd64 by default, arm64
# with --goarch), and check that it is static: the image's run image (run-static) has no
# libc. Uses the Go toolchain the workflow set up from the module's go.mod, the one the
# tests ran with.
#
# Usage: go-build-static.sh [--goarch amd64|arm64|host] [--x IMPORTPATH.NAME=VALUE]... OUTPUT PACKAGE
#   run from the Go module directory
#   --goarch     the target architecture (amd64); the arm64 image build runs it on a native
#                arm64 runner, where this is a native build, not a cross compile. "host"
#                is the architecture of this machine, for the staging scripts that run on
#                the runner of the image they build.
#   --x          a string variable to stamp at link time (-ldflags -X), e.g. a version
#   OUTPUT       the binary to write
#   PACKAGE      the main package, e.g. ./cmd/bridge/
# Env: GO (go)
set -euo pipefail

die() { echo "go-build-static: $*" >&2; exit 2; }

# valid_stamp IMPORTPATH.NAME=VALUE: true when the stamp is one -X flag with no spaces
# or quotes, so it passes through -ldflags unchanged.
valid_stamp() {
  [[ "$1" =~ ^[A-Za-z0-9_./-]+\.[A-Za-z_][A-Za-z0-9_]*=[A-Za-z0-9_.+-]*$ ]]
}

# valid_goarch ARCH: true for an architecture the images ship, or "host".
valid_goarch() {
  [[ "$1" == amd64 || "$1" == arm64 || "$1" == host ]]
}

# resolve_goarch ARCH: ARCH, or the Go architecture of this machine for "host" (GOARCH_MACHINE
# replaces the output of `uname -m`, for the tests).
resolve_goarch() {
  [ "$1" = host ] || { echo "$1"; return; }
  case "${GOARCH_MACHINE:-$(uname -m)}" in
    x86_64 | amd64) echo amd64 ;;
    aarch64 | arm64) echo arm64 ;;
    *) die "no Go architecture for $(uname -m): amd64 and arm64 only" ;;
  esac
}

# link_flags STAMP...: the -ldflags value: strip the symbol table and DWARF, then each stamp.
link_flags() {
  local flags="-s -w" stamp
  for stamp in "$@"; do flags+=" -X ${stamp}"; done
  printf '%s\n' "$flags"
}

# is_static BINARY: true when the Go build info records a build with cgo off.
is_static() {
  grep -qx $'\tbuild\tCGO_ENABLED=0' <<<"$("${GO:-go}" version -m "$1")"
}

main() {
  local stamps=() goarch=amd64
  while [ $# -gt 0 ]; do
    case "$1" in
      --x)
        valid_stamp "${2:-}" || die "--x needs IMPORTPATH.NAME=VALUE without spaces, got: ${2:-}"
        stamps+=("$2"); shift 2 ;;
      --goarch)
        valid_goarch "${2:-}" || die "--goarch needs amd64, arm64 or host, got: ${2:-}"
        goarch="$2"; shift 2 ;;
      --) shift; break ;;
      -*) die "unknown option: $1" ;;
      *) break ;;
    esac
  done
  [ $# -eq 2 ] || die "usage: go-build-static.sh [--goarch amd64|arm64|host] [--x IMPORTPATH.NAME=VALUE]... OUTPUT PACKAGE"
  local output="$1" package="$2"
  goarch="$(resolve_goarch "$goarch")"

  CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" "${GO:-go}" build -trimpath \
    -ldflags "$(link_flags ${stamps[@]+"${stamps[@]}"})" -o "$output" "$package"
  is_static "$output" || die "${output} was not built with CGO_ENABLED=0"
  echo "built ${output} (static, linux/${goarch})"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
