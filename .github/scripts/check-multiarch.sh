#!/usr/bin/env bash
# Check that every image the operator chart pins is a multi-arch index that lists both
# linux/amd64 and linux/arm64: the Kubemoot images and the third-party ones (NATS,
# CloudNativePG, the PostgreSQL image, and any other the chart renders). An image that is a
# single manifest, an index without a platform, or unreadable fails.
#
# Usage: check-multiarch.sh [RENDERED.yaml ...]
# With no argument it renders the operator chart with helm (defaults, and
# quickstart/operator-values.yaml); with file arguments it reads those rendered manifests
# ("-" reads stdin). Images are found as the string field `image` of every object that
# also has a `name` (a container, an init container).
#
# The chart's Kubemoot images carry the placeholder tag 0.0.0 in the repository (a release
# stamps the real one). A placeholder tag is never read as an answer: set MULTIARCH_TAG to
# the tag that holds the index to check (for example the commit sha of a main build) and,
# for a registry other than the one the chart names, MULTIARCH_REWRITE=FROM=TO (a prefix
# replaced in each reference, for example ghcr.io/kubemoot=registry.example/kubemoot). A
# chart that pins a placeholder with no MULTIARCH_TAG fails.
#
# Exceptions: check-multiarch.exceptions in this directory (override: CHECK_EXCEPTIONS), one
# line per image "name|reason": the image name is the last path segment, as `kubemoot-operator`
# for ghcr.io/kubemoot/kubemoot-operator:0.0.0. Only an image the quickstart does not run may
# be listed: a name in QUICKSTART_COMPONENTS (quickstart-images.sh) is refused, a line with no
# reason is refused, and a line that matches no image of the chart fails, so a fixed image
# cannot leave a stale exception.
#
# Env: CRANE (crane), CRANE_FLAGS (extra flags for every crane call, for example --insecure
# for the in-cluster Harbor), MULTIARCH_TAG, MULTIARCH_REWRITE, CHECK_EXCEPTIONS,
# CHECK_CHART (the chart to render, operator/chart/kubemoot-operator).
# Exit status: 0 every image is multi-arch (or excepted), 1 findings, 64 a tool, usage,
# render or exceptions-file error. Tested by test-check-multiarch.sh (short, with a fake
# crane); the run against the real registry is a Staging job (medium).
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=quickstart-images.sh
source "${here}/quickstart-images.sh"

die() { echo "check-multiarch: $*" >&2; exit 64; }

# manifest_images: the distinct image references in the rendered manifests on stdin.
manifest_images() {
  yq eval-all -o=json '.' | jq -rs '[.. | objects | select(has("name")) | .image? | strings | select(length > 0)] | unique[]'
}

# resolve_ref REF: the reference to read: the rewrite applied, a placeholder tag replaced.
# Fails (return 2) for a placeholder tag with no MULTIARCH_TAG.
resolve_ref() {
  local ref="$1" from to
  if [ -n "${MULTIARCH_REWRITE:-}" ]; then
    from="${MULTIARCH_REWRITE%%=*}"
    to="${MULTIARCH_REWRITE#*=}"
    case "$ref" in "${from}"*) ref="${to}${ref#"${from}"}" ;; esac
  fi
  case "$ref" in
    *:0.0.0 | *:0.0.0@sha256:*)
      [ -n "${MULTIARCH_TAG:-}" ] || return 2
      ref="${ref%%:0.0.0*}:${MULTIARCH_TAG}" ;;
  esac
  printf '%s\n' "$ref"
}

# platforms REF: the platforms the index at REF lists, sorted, one per line. Return 1 when
# REF cannot be read, 3 when it is not an index.
platforms() {
  local manifest
  # shellcheck disable=SC2086 # CRANE_FLAGS is a list of flags
  manifest="$("${CRANE:-crane}" manifest ${CRANE_FLAGS:-} "$1" 2>/dev/null)" || return 1
  jq -er 'if (.manifests // null) == null then error("not an index") else . end
    | [.manifests[] | "\(.platform.os // "")/\(.platform.architecture // "")"] | sort | .[]' <<<"$manifest" 2>/dev/null || return 3
}

declare -A accepted=() used=()

# load_exceptions FILE: fill accepted[name]=reason; refuse a line with no reason or one
# that names a quickstart component.
load_exceptions() {
  local line name reason
  [ -f "$1" ] || die "exception file not found: $1"
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in '' | '#'*) continue ;; esac
    name="${line%%|*}"
    reason="${line#*|}"
    { [ "$name" != "$line" ] && [ -n "$name" ] && [ -n "${reason// /}" ]; } || die "bad exception line (want name|reason): ${line}"
    if grep -qxE "(${QUICKSTART_COMPONENTS})" <<<"$name"; then
      die "${name} is a quickstart component and can never be an exception"
    fi
    accepted["$name"]="$reason"
  done <"$1"
}

# image_problem REF: print why the image is not multi-arch and return 1; when it lists both
# platforms, print them on one line and return 0.
image_problem() {
  local ref="$1" read_ref plats rc=0 want
  read_ref="$(resolve_ref "$ref")" || {
    echo "the chart pins a placeholder tag and MULTIARCH_TAG is not set"
    return 1
  }
  plats="$(platforms "$read_ref")" || rc=$?
  case "$rc" in
    0) ;;
    3) echo "${read_ref} is a single-platform manifest, not an index"; return 1 ;;
    *) echo "cannot read ${read_ref} from the registry"; return 1 ;;
  esac
  for want in linux/amd64 linux/arm64; do
    grep -qx "$want" <<<"$plats" || { echo "${read_ref} lists [$(paste -sd' ' <<<"$plats")], missing ${want}"; return 1; }
  done
  paste -sd' ' <<<"$plats"
}

# check_image REF: print the result and return 1 for a finding. An excepted image that is
# multi-arch after all is a finding too: its exception is stale.
check_image() {
  local ref="$1" name problem rc=0
  name="$(image_name "$ref")"
  problem="$(image_problem "$ref")" || rc=$?
  if [ -n "${accepted[$name]+x}" ]; then
    used["$name"]=1
    if [ "$rc" -eq 0 ]; then
      echo "stale exception, ${ref} lists both platforms now: ${name}|${accepted[$name]}"
      return 1
    fi
    echo "excepted ${ref}: ${accepted[$name]}"
    return 0
  fi
  if [ "$rc" -ne 0 ]; then
    echo "${ref}: ${problem}"
    return 1
  fi
  echo "ok ${ref}: ${problem}"
}

# check_images: reads the references on stdin; returns 1 on a finding or a stale exception.
check_images() {
  local ref status=0 name
  while IFS= read -r ref; do
    [ -n "$ref" ] || continue
    check_image "$ref" || status=1
  done
  for name in "${!accepted[@]}"; do
    [ -n "${used[$name]+x}" ] && continue
    echo "stale exception, it matches no image of the chart: ${name}|${accepted[$name]}"
    status=1
  done
  return "$status"
}

main() {
  for tool in yq jq; do command -v "$tool" >/dev/null || die "$tool is required"; done
  command -v "${CRANE:-crane}" >/dev/null || die "crane is required"
  load_exceptions "${CHECK_EXCEPTIONS:-${here}/check-multiarch.exceptions}"
  local images
  if [ "$#" -gt 0 ]; then
    images="$(for f in "$@"; do if [ "$f" = - ]; then cat; else cat "$f"; fi; done | manifest_images)" || die "cannot read the manifests"
  else
    command -v helm >/dev/null || die "helm is required to render the chart"
    local chart="${CHECK_CHART:-operator/chart/kubemoot-operator}"
    helm dependency build "$chart" >/dev/null || die "helm dependency build failed: ${chart}"
    images="$({ helm template check "$chart"; echo '---'; helm template check "$chart" -f quickstart/operator-values.yaml; } | manifest_images)" \
      || die "helm template failed: ${chart}"
  fi
  [ -n "$images" ] || die "the manifests name no image: a failed render must not read as clean"
  check_images <<<"$images"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
