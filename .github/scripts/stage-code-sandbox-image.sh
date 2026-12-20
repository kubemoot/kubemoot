#!/usr/bin/env bash
# Stage the files the code-sandbox image packages next to code-sandbox/image/: the statically
# linked server and, in reader-bin/, the reader-mode tools (build-sandbox-tools.sh), built for the machine this runs on (an arm64 runner for the arm64 image).
# The amd64 image packages the binary its test job builds; this is the same build, the
# same flags and the same static check, for the arm64 image build, whose job has no test job
# to take a binary from.
#
# Usage: .github/scripts/stage-code-sandbox-image.sh DEST_DIR   (run from the repository root)
# Env: GO_BUILD_STATIC (the go-build-static.sh next to this script)
set -euo pipefail

die() { echo "stage-code-sandbox-image: $*" >&2; exit 2; }

main() {
  [ $# -eq 1 ] || die "usage: stage-code-sandbox-image.sh DEST_DIR"
  local dest here build
  dest="$(mkdir -p "$1" && cd "$1" && pwd)"
  here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  build="${GO_BUILD_STATIC:-${here}/go-build-static.sh}"
  [ -d "${here}/../../code-sandbox" ] || die "no code-sandbox directory in the repository"
  (cd "${here}/../../code-sandbox" && "$build" --goarch host "${dest}/code-sandbox" ./cmd/code-sandbox/)
  chmod 0755 "${dest}/code-sandbox"
  GO_BUILD_STATIC="$build" "${here}/build-sandbox-tools.sh" --goarch host "${dest}/reader-bin"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
