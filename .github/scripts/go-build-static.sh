#!/usr/bin/env bash
# Build the statically linked Linux amd64 binary a Go image packages, and check that it
# is static: the image's run image (run-static) has no libc. Uses the Go toolchain the
# workflow set up from the module's go.mod, the one the tests ran with.
#
# Usage: go-build-static.sh [--arm64] [--x IMPORTPATH.NAME=VALUE]... OUTPUT PACKAGE
#   run from the Go module directory
#   --arm64      also build OUTPUT.arm64 for linux/arm64 (a pure Go cross-compile; nothing
#                runs the arm64 binary here). build-go-binary-image.yaml adds it to the
#                image as the arm64 half of a multi-arch index.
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

# link_flags STAMP...: the -ldflags value: strip the symbol table and DWARF, then each stamp.
link_flags() {
  local flags="-s -w" stamp
  for stamp in "$@"; do flags+=" -X ${stamp}"; done
  printf '%s\n' "$flags"
}

# is_static BINARY: true when the Go build info records a build with cgo off.
is_static() {
  "${GO:-go}" version -m "$1" | grep -qx $'\tbuild\tCGO_ENABLED=0'
}

# build_one ARCH OUTPUT PACKAGE STAMP...: build one static linux binary and check it.
build_one() {
  local arch="$1" output="$2" package="$3"
  shift 3
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" "${GO:-go}" build -trimpath \
    -ldflags "$(link_flags ${@+"$@"})" -o "$output" "$package"
  is_static "$output" || die "${output} was not built with CGO_ENABLED=0"
  echo "built ${output} (static, linux/${arch})"
}

main() {
  local stamps=() arm64=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --arm64) arm64=1; shift ;;
      --x)
        valid_stamp "${2:-}" || die "--x needs IMPORTPATH.NAME=VALUE without spaces, got: ${2:-}"
        stamps+=("$2"); shift 2 ;;
      --) shift; break ;;
      -*) die "unknown option: $1" ;;
      *) break ;;
    esac
  done
  [ $# -eq 2 ] || die "usage: go-build-static.sh [--x IMPORTPATH.NAME=VALUE]... OUTPUT PACKAGE"
  local output="$1" package="$2"

  build_one amd64 "$output" "$package" ${stamps[@]+"${stamps[@]}"}
  [ -z "$arm64" ] || build_one arm64 "${output}.arm64" "$package" ${stamps[@]+"${stamps[@]}"}
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
