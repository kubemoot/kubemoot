#!/usr/bin/env bash
# Stage a Spring Boot jar, exploded, for the arm64 half of an image built with Paketo buildpacks: a boot jar is
# portable, so the arm64 job builds the same jar the amd64 job tested (see arm64-prepare-lib.sh for the contract).
#
# Usage: arm64-prepare-jar.sh --java-version N
# Env: DOWNLOAD_DIR  the directory the tested jar artifact was downloaded into (one *.jar)
# Tested by test-arm64-prepare.sh.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=arm64-prepare-lib.sh
source "${here}/arm64-prepare-lib.sh"

main() {
  local java=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --java-version) java="${2:?--java-version needs a value}"; shift 2 ;;
      *) a64_die "unknown option: $1" ;;
    esac
  done
  a64_need_dirs
  a64_match java-version "$java" '^[0-9]+$'
  local jars=("${DOWNLOAD_DIR:?DOWNLOAD_DIR required}"/*.jar)
  [ "${#jars[@]}" -eq 1 ] && [ -f "${jars[0]}" ] || a64_die "want one boot jar, found: ${jars[*]}"
  unzip -q "${jars[0]}" -d "${APP_DIR}"
  a64_emit --builder builder-java-tiny --run-image run-tiny \
    --env "BP_JVM_VERSION=${java}" --env BP_SPRING_CLOUD_BINDINGS_DISABLED=true
  a64_emit_oci Apache-2.0
}

main "$@"
