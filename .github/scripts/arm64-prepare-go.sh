#!/usr/bin/env bash
# Stage a statically linked Go binary for the arm64 half of an image built with Paketo buildpacks
# (the arm64 twin of build-go-binary-image.yaml's amd64 build; see arm64-prepare-lib.sh for the contract).
#
# Usage: arm64-prepare-go.sh --module DIR --package PKG --binary NAME [--version-var IMPORT.VAR]
#   --module       the Go module directory in the repository
#   --package      the main package, relative to the module (./cmd/x/ or .)
#   --binary       the file name of the binary; the image runs /workspace/NAME
#   --version-var  the variable stamped with the first 8 characters of GITHUB_SHA (default none)
# Env: GO_BUILD_STATIC (the build script; default .github/scripts/go-build-static.sh), GITHUB_SHA.
# Tested by test-arm64-prepare.sh.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=arm64-prepare-lib.sh
source "${here}/arm64-prepare-lib.sh"

main() {
  local module="" package="" binary="" var=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --module) module="${2:?--module needs a value}"; shift 2 ;;
      --package) package="${2:?--package needs a value}"; shift 2 ;;
      --binary) binary="${2:?--binary needs a value}"; shift 2 ;;
      --version-var) var="${2:?--version-var needs a value}"; shift 2 ;;
      *) a64_die "unknown option: $1" ;;
    esac
  done
  a64_need_dirs
  a64_match binary "$binary" '^[A-Za-z0-9][A-Za-z0-9._-]*$'
  a64_match module "$module" '^[A-Za-z0-9][A-Za-z0-9._/-]*$'
  a64_match package "$package" '^[A-Za-z0-9./_-]+$'
  a64_match version-var "$var" '^([A-Za-z0-9_./-]+\.[A-Za-z_][A-Za-z0-9_]*)?$'
  [ -f "${module}/go.mod" ] || a64_die "${module}/go.mod not found"

  local build stamp=() out repo sha8
  repo="$(pwd)"
  build="${GO_BUILD_STATIC:-${repo}/.github/scripts/go-build-static.sh}"
  sha8="${GITHUB_SHA:?GITHUB_SHA required}"
  [ -z "$var" ] || stamp=(--x "${var}=${sha8:0:8}")
  out="${APP_DIR}/${binary}"
  (cd "$module" && GOTOOLCHAIN=local bash "$build" --goarch arm64 ${stamp[@]+"${stamp[@]}"} "$out" "$package")
  chmod 0755 "$out"

  a64_emit --builder builder-java-tiny --run-image run-static \
    --buildpack paketo-buildpacks/procfile --buildpack paketo-buildpacks/image-labels \
    --env "BP_PROCFILE_DEFAULT_PROCESS=/workspace/${binary}" --env BP_DIRECT_PROCESS=true
  a64_emit_oci Apache-2.0
}

main "$@"
