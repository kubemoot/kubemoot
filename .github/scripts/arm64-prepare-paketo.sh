#!/usr/bin/env bash
# Stage a directory image (build-paketo-image.yaml's context) for the arm64 half of an image built with Paketo
# buildpacks; see arm64-prepare-lib.sh for the contract.
#
# Usage: arm64-prepare-paketo.sh --context DIR --builder B --run-image R --license L
#          [--executables PATH...] [--buildpacks ID...] [--artifact NAME --stage SCRIPT]
#   --context      the directory that holds the application and its buildpacks.env
#   --executables  files in the directory to make executable: every argument up to the next option
#   --buildpacks   extra buildpack ids: every argument up to the next option
#   --artifact     the amd64 build's artifact name, when the image packages files of the amd64 job: then --stage must
#                  name the repository script that builds those files for arm64 into the directory it is given
# Env: PAKETO_BUILD_ARGS (default .github/scripts/paketo-build-args.sh).
# Tested by test-arm64-prepare.sh.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=arm64-prepare-lib.sh
source "${here}/arm64-prepare-lib.sh"

main() {
  local context="" builder="" run_image="" license="" artifact="" stage="" id path
  local exes=() packs=()
  while [ $# -gt 0 ]; do
    case "$1" in
      --context) context="${2:?--context needs a value}"; shift 2 ;;
      --builder) builder="${2:?--builder needs a value}"; shift 2 ;;
      --run-image) run_image="${2:?--run-image needs a value}"; shift 2 ;;
      --license) license="${2:?--license needs a value}"; shift 2 ;;
      --artifact) artifact="${2:?--artifact needs a value}"; shift 2 ;;
      --stage) stage="${2:?--stage needs a value}"; shift 2 ;;
      --executables) shift; while [ $# -gt 0 ] && [[ "$1" != --* ]]; do exes+=("$1"); shift; done ;;
      --buildpacks) shift; while [ $# -gt 0 ] && [[ "$1" != --* ]]; do packs+=("$1"); shift; done ;;
      *) a64_die "unknown option: $1" ;;
    esac
  done
  a64_need_dirs
  a64_match context "$context" '^[A-Za-z0-9][A-Za-z0-9._/-]*$'
  a64_match builder "$builder" '^[A-Za-z0-9][A-Za-z0-9._-]*$'
  a64_match run-image "$run_image" '^[A-Za-z0-9][A-Za-z0-9._-]*$'
  a64_match license "$license" '^[A-Za-z0-9][A-Za-z0-9.+-]*$'
  # A stage script may live under .github (a leading dot), never above the checkout.
  a64_match stage "$stage" '^(\.?[A-Za-z0-9][A-Za-z0-9._/-]*)?$'
  [[ "$stage" != *..* ]] || a64_die "stage script ${stage} leaves the checkout"
  for path in "${exes[@]+"${exes[@]}"}"; do a64_match executable "$path" '^[A-Za-z0-9._/-]+$'; done
  for id in "${packs[@]+"${packs[@]}"}"; do a64_match buildpack "$id" '^[A-Za-z0-9._/-]+$'; done
  [ -f "${context}/buildpacks.env" ] || a64_die "${context}/buildpacks.env not found"
  if [ -n "$artifact" ] && [ -z "$stage" ]; then
    a64_die "the image packages the files of the amd64 artifact ${artifact}; --stage must name the script that builds them for arm64"
  fi
  [ -z "$stage" ] || [ -f "$stage" ] || a64_die "stage script ${stage} not found"

  cp -a "${context}/." "${APP_DIR}/"
  [ -z "$stage" ] || GOTOOLCHAIN=local bash "$stage" "${APP_DIR}"
  for path in "${exes[@]+"${exes[@]}"}"; do
    [ -f "${APP_DIR}/${path}" ] || a64_die "no file to make executable: ${path}"
    chmod 0755 "${APP_DIR}/${path}"
  done
  bash "${PAKETO_BUILD_ARGS:-${here}/paketo-build-args.sh}" "${APP_DIR}/buildpacks.env" >> "${ARGS_FILE}"
  for id in "${packs[@]+"${packs[@]}"}"; do a64_emit --buildpack "$id"; done
  a64_emit --builder "$builder" --run-image "$run_image"
  a64_emit_oci "$license"
}

main "$@"
