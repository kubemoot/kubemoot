#!/usr/bin/env bash
# Build a Quarkus native binary on the arm64 runner (GraalVM native-image cannot cross-compile), run the native
# checks of the amd64 build against it, and stage it for the arm64 half of the image (see arm64-prepare-lib.sh for
# the contract). GraalVM, the native toolchain, crane and python are set up by the shared job.
#
# Usage: arm64-prepare-native.sh --component agent-runtime|placement-service
# Env: NATIVE_CHECKS_DIR (default .github/scripts; a test points it at fakes), GRADLE (default ./gradlew)
# Tested by test-arm64-prepare.sh.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=arm64-prepare-lib.sh
source "${here}/arm64-prepare-lib.sh"

checks="${NATIVE_CHECKS_DIR:-.github/scripts}"

# build_native DIR: the Gradle native build of component DIR.
build_native() {
  (cd "$1" && chmod +x gradlew && "${GRADLE:-./gradlew}" quarkusBuild \
    -Dquarkus.native.enabled=true -Dquarkus.native.container-build=false -Dquarkus.package.jar.enabled=false)
}

# the_binary DIR: the one native runner of DIR/build.
the_binary() {
  local runners=("$1"/build/*-runner)
  [ "${#runners[@]}" -eq 1 ] && [ -f "${runners[0]}" ] || a64_die "want one native binary, found: ${runners[*]}"
  echo "${runners[0]}"
}

# check_boot COMPONENT BINARY: the component's own start-up check.
check_boot() {
  case "$1" in
    agent-runtime) bash "${checks}/run-native-check.sh" "$2" ;;
    placement-service)
      bash "${checks}/check-native-boot.sh" "$2" 18080 \
        NATS_URL=nats://127.0.0.1:14222 HOSTNAME=placement-boot-check \
        KUBEMOOT_PLACEMENT_LEASE_SECONDS=9 KUBEMOOT_PLACEMENT_TICKET_TTL_SECONDS=120 \
        KUBEMOOT_PLACEMENT_DEFAULT_POLICY=algorithm ;;
  esac
}

main() {
  local component=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --component) component="${2:?--component needs a value}"; shift 2 ;;
      *) a64_die "unknown option: $1" ;;
    esac
  done
  a64_need_dirs
  case "$component" in agent-runtime | placement-service) ;; *) a64_die "bad component: ${component}" ;; esac
  [ -d "$component" ] || a64_die "${component} not found"

  build_native "$component"
  bash "${checks}/check-native-target.sh" "${component}/build"
  local binary
  binary="$(the_binary "$component")"
  check_boot "$component" "$binary"
  PLATFORM=linux/arm64 bash "${checks}/check-native-libs.sh" "$binary" run-tiny

  cp "$binary" "${APP_DIR}/application"
  cp "${component}/src/main/buildpacks/Procfile" "${APP_DIR}/Procfile"
  a64_emit --builder builder-java-tiny --run-image run-tiny \
    --buildpack paketo-buildpacks/procfile --buildpack paketo-buildpacks/image-labels --env BP_DIRECT_PROCESS=true
  a64_emit_oci Apache-2.0
}

main "$@"
