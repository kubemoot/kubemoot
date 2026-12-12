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
#   quickstart-released.sh install-args  the registry flags of `kmctl install`, one per line
#
# Environment:
#   REGISTRY       registry and project that hold charts/kubemoot-operator and the images,
#                  for example ghcr.io/kubemoot (required)
#   CHART_VERSION  (choose) the chart version; empty: the highest final version in REGISTRY
#   REHEARSAL      (choose) true when REGISTRY holds a candidate: the verdict names it as a rehearsal
#   SCAFFOLD_DIR   (choose) where the check scripts of this run are
#   VERSION, CHART_REF  (images, install-args) the outputs of choose
#   GITHUB_OUTPUT  (choose) the step output file; stdout when unset
# Sourced (by the tests), it defines the functions only. Tested by test-quickstart-released.sh.
set -euo pipefail

CHART_NAME="charts/kubemoot-operator"
VALUES="${VALUES:-quickstart/operator-values.yaml}"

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
      --values "$VALUES" $flag \
    | bash "${here}/quickstart-images.sh"
}

# install_args: the flags that make `kmctl install` take the chart and the images from REGISTRY.
# kmctl takes --version with --manifests only from a named registry (--source), because the
# GitHub Release that carries the manifests does not exist yet when Publish Release runs this.
install_args() {
  printf '%s\n' --version "${VERSION:?VERSION required}" --source "oci://${REGISTRY:?REGISTRY required}" --manifests quickstart
}

main() {
  case "${1:-}" in
    choose) choose ;;
    images) images ;;
    install-args) install_args ;;
    *) echo "usage: quickstart-released.sh choose|images|install-args" >&2; return 64 ;;
  esac
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
