#!/usr/bin/env bash
# The released path of the Quickstart workflow, in one place for its two uses: the published
# chart after Publish Release publishes (registry ghcr.io/kubemoot) and the rehearsal of that
# same path on a candidate during a dry run (registry: the in-job registry that holds the
# candidate). Only the registry differs, so a step that breaks in a real publish breaks in the
# rehearsal first.
#
# Usage:
#   quickstart-released.sh choose        the chart under test, as step outputs
#   quickstart-released.sh images        the component images the chart pins (stdout)
#   quickstart-released.sh install-args  the registry flags of `kubectl kmoot install`, one per line
#   quickstart-released.sh check-verdict a rehearsal ran and passed: VERDICTS is exactly one PASS
#                                        for "rehearsal chart VERSION" (the Quickstart workflow's verdicts output)
#
# Environment:
#   REGISTRY       registry and project that hold charts/kubemoot-operator and the images,
#                  for example ghcr.io/kubemoot (required)
#   CHART_VERSION  (choose) the chart version; empty: the highest final version in REGISTRY
#   REHEARSAL      (choose) true when REGISTRY holds a candidate: the verdict names it as a rehearsal
#   SCAFFOLD_DIR   (choose) where the check scripts of this run are
#   RELEASE_DIR    (images, install-args) the directory the release is checked out in, relative to the
#                  workspace; empty: the workspace root (the installer manifests and values are in quickstart/)
#   VERSION, CHART_REF  (images, install-args, check-verdict) the outputs of choose
#   VERDICTS       (check-verdict) RESULT:SUBJECT per copy, joined by "|"
#   GITHUB_OUTPUT  (choose) the step output file; stdout when unset
# Sourced (by the tests), it defines the functions only. Tested by test-quickstart-released.sh.
set -euo pipefail

CHART_NAME="charts/kubemoot-operator"

# release_path NAME: NAME inside the release checkout (RELEASE_DIR), or NAME itself when there is none.
release_path() { echo "${RELEASE_DIR:+${RELEASE_DIR}/}$1"; }

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# plain_http_flag: --plain-http for a registry on this machine (the rehearsal's), nothing otherwise.
plain_http_flag() {
  local registry="${REGISTRY:-}"
  case "${registry%%/*}" in
    localhost | localhost:* | 127.0.0.1 | 127.0.0.1:*) echo "--plain-http" ;;
  esac
}

# out NAME VALUE: a step output.
out() { echo "$1=$2" >> "${GITHUB_OUTPUT:-/dev/stdout}"; }

# choose: resolve the chart and write its step outputs: ref, version, checkout (the tag whose
# installer manifests match the chart), subject (the verdict's subject) and scaffold_dir.
choose() {
  local registry="${REGISTRY:?REGISTRY required}" version="${CHART_VERSION:-}" ref flag subject
  if [ "${REHEARSAL:-false}" = true ] && [ -z "$version" ]; then
    echo "a rehearsal tests one candidate: CHART_VERSION (X.Y.Z-rc.N) required" >&2
    return 1
  fi
  ref="oci://${registry}/${CHART_NAME}"
  flag="$(plain_http_flag)"
  if [ -z "$version" ]; then
    # helm resolves an OCI chart without --version to its highest final version.
    # shellcheck disable=SC2086 # flag is one word or nothing
    version="$(helm show chart "$ref" $flag | sed -n 's/^version: //p')"
  fi
  [ -n "$version" ] || { echo "no published chart found at ${ref}" >&2; return 1; }
  subject="chart ${version}"
  [ "${REHEARSAL:-false}" != true ] || subject="rehearsal ${subject}"
  echo "Testing ${ref} ${version} (${subject})" >&2
  out ref "$ref"
  out version "$version"
  out checkout "operator-chart-v${version}"
  out subject "$subject"
  out scaffold_dir "${SCAFFOLD_DIR:?SCAFFOLD_DIR required}"
}

# images: the component images the chart pins, as the candidate export lists them.
images() {
  local flag
  flag="$(plain_http_flag)"
  # shellcheck disable=SC2086 # flag is one word or nothing
  helm template q "${CHART_REF:?CHART_REF required}" --version "${VERSION:?VERSION required}" \
      --values "${VALUES:-$(release_path quickstart/operator-values.yaml)}" $flag \
    | bash "${here}/quickstart-images.sh"
}

# install_args: the flags that make `kubectl kmoot install` take the chart and the images from REGISTRY.
# kmoot takes --version with --manifests only from a named registry (--source), because the
# GitHub Release that carries the manifests does not exist yet when Publish Release runs this.
# A registry on this machine (the rehearsal's) speaks plain HTTP: helm needs --plain-http even
# for localhost, which kmoot adds only with --insecure-registry and an oci+http:// source.
install_args() {
  local scheme="oci" insecure=()
  if [ -n "$(plain_http_flag)" ]; then scheme="oci+http" insecure=(--insecure-registry); fi
  printf '%s\n' --version "${VERSION:?VERSION required}" --source "${scheme}://${REGISTRY:?REGISTRY required}" --manifests "$(release_path quickstart)" "${insecure[@]}"
}

# check_verdict: succeed only when the rehearsal ran and passed. A reusable-workflow call reports
# success when its inner job was skipped, so the verdict itself is what is read.
check_verdict() {
  local want="PASS:rehearsal chart ${VERSION:?VERSION required}" got="${VERDICTS-}"
  if [ "$got" = "$want" ]; then echo "the rehearsal passed: ${got}"; return 0; fi
  echo "the rehearsal did not pass: want '${want}', got '${got:-no verdict}'" >&2
  return 1
}

main() {
  case "${1:-}" in
    choose) choose ;;
    images) images ;;
    install-args) install_args ;;
    check-verdict) check_verdict ;;
    *) echo "usage: quickstart-released.sh choose|images|install-args|check-verdict" >&2; return 64 ;;
  esac
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
