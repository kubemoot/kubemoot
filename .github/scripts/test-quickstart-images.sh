#!/usr/bin/env bash
# Tests for quickstart-images.sh.
# Usage: bash .github/scripts/test-quickstart-images.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=/dev/null
source "${here}/quickstart-images.sh"
failures=0
check() {
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi
}
status() { if "$@" >/dev/null 2>&1; then echo 0; else echo 1; fi; }

d=$(printf 'a%.0s' {1..64})
manifests="image: ghcr.io/kubemoot/kubemoot-operator:0.94.1-rc.3
image: ghcr.io/kubemoot/agent-runtime:0.94.1-rc.3
image: ghcr.io/kubemoot/agent-runtime:0.94.1-rc.3
image: \"ghcr.io/kubemoot/discussion-gateway:0.94.1-rc.3\"
image: ghcr.io/kubemoot/placement-service:0.94.1-rc.3
image: ghcr.io/kubemoot/code-sandbox:0.94.1-rc.3
url: http://dashboard.kubemoot.svc/dashboard
image: ghcr.io/kubemoot/dashboard:0.94.1-rc.1"

check "distinct component images, standalone images and paths left out" \
  "ghcr.io/kubemoot/agent-runtime:0.94.1-rc.3 ghcr.io/kubemoot/dashboard:0.94.1-rc.1 ghcr.io/kubemoot/discussion-gateway:0.94.1-rc.3 ghcr.io/kubemoot/kubemoot-operator:0.94.1-rc.3 ghcr.io/kubemoot/placement-service:0.94.1-rc.3" \
  "$(quickstart_images <<<"$manifests" | paste -sd' ')"
check "the MCP gateway and bridge of the scaffolded crew are found" \
  "ghcr.io/kubemoot/mcp-bridge:1.0.0 ghcr.io/kubemoot/mcp-gateway:1.0.0" \
  "$(quickstart_images <<<"image: ghcr.io/kubemoot/mcp-gateway:1.0.0
image: ghcr.io/kubemoot/mcp-bridge:1.0.0
image: ghcr.io/kubemoot/mcp-gateway-extra:1.0.0" | paste -sd' ')"
check "a digest-pinned image is found" "reg.example/kubemoot/agent-runtime@sha256:${d}" \
  "$(quickstart_images <<<"image: reg.example/kubemoot/agent-runtime@sha256:${d}")"
check "a tag with a digest is found whole" "reg.example/kubemoot/agent-runtime:1.0.0-rc.1@sha256:${d}" \
  "$(quickstart_images <<<"image: reg.example/kubemoot/agent-runtime:1.0.0-rc.1@sha256:${d}")"
check "a short digest is not an image" "" "$(quickstart_images <<<"image: reg.example/kubemoot/agent-runtime@sha256:abc")"
check "the parts of a tagged reference" "agent-runtime|0.94.1-rc.3|" \
  "$(r=ghcr.io/kubemoot/agent-runtime:0.94.1-rc.3; echo "$(image_name "$r")|$(image_tag "$r")|$(image_digest "$r")")"
check "the parts of a digest reference" "agent-runtime||sha256:${d}" \
  "$(r=reg.example/kubemoot/agent-runtime@sha256:${d}; echo "$(image_name "$r")|$(image_tag "$r")|$(image_digest "$r")")"
check "the parts of a tag and digest reference" "agent-runtime|1.0.0|sha256:${d}" \
  "$(r=reg.example:5000/kubemoot/agent-runtime:1.0.0@sha256:${d}; echo "$(image_name "$r")|$(image_tag "$r")|$(image_digest "$r")")"

check "core present passes" "0" "$(quickstart_images <<<"$manifests" | status quickstart_require_core)"
check "a missing core component fails" "1" \
  "$(quickstart_images <<<"$(grep -v agent-runtime <<<"$manifests")" | status quickstart_require_core)"
check "a missing placement service fails: it runs in every install" "1" \
  "$(quickstart_images <<<"$(grep -v placement-service <<<"$manifests")" | status quickstart_require_core)"
check "the placement service is named in the error" "ERROR: the chart pins no placement-service image" \
  "$(quickstart_images <<<"$(grep -v placement-service <<<"$manifests")" | quickstart_require_core 2>&1 || true)"
check "no images at all fails" "1" "$(quickstart_images <<<"kind: ConfigMap" | status quickstart_require_core)"
check "no images at all says so" "ERROR: the chart names no Kubemoot component image" \
  "$(quickstart_images <<<"kind: ConfigMap" | quickstart_require_core 2>&1 || true)"
check "the CLI prints the list" "5" "$(bash "${here}/quickstart-images.sh" <<<"$manifests" | wc -l | tr -d ' ')"
check "the CLI fails on no images" "1" "$(bash "${here}/quickstart-images.sh" <<<"nothing" >/dev/null 2>&1 && echo 0 || echo 1)"

check "the Moot store is a loaded component" "ghcr.io/kubemoot/moot-store:1.0.0" \
  "$(quickstart_images <<<"image: ghcr.io/kubemoot/moot-store:1.0.0")"
check "the query service and indexer of the resume RAGSource are loaded" \
  "ghcr.io/kubemoot/indexer:1 ghcr.io/kubemoot/query-service-go:1" \
  "$(quickstart_images <<<"image: ghcr.io/kubemoot/query-service-go:1
image: ghcr.io/kubemoot/indexer:1
image: ghcr.io/kubemoot/query-service:1" | paste -sd' ')"
check "the test-runner of the pre-delete hook is loaded" "ghcr.io/kubemoot/test-runner:0.351.0-rc.320" \
  "$(quickstart_images <<<"image: ghcr.io/kubemoot/test-runner:0.351.0-rc.320")"
check "the CLI prints the Moot store with the rest" "6" \
  "$(bash "${here}/quickstart-images.sh" <<<"${manifests}
value: \"ghcr.io/kubemoot/moot-store:0.94.1-rc.3\"" | wc -l | tr -d ' ')"

# Every Kubemoot image the chart pins is either loaded or named as not run by the quickstart.
# Rendered from the chart itself, with the defaults and with the quickstart's values, so a new
# component fails here until it is placed in one of the two lists.
chart="${here}/../../operator/chart/kubemoot-operator"
if command -v helm >/dev/null 2>&1; then
  helm dependency build "$chart" >/dev/null 2>&1 || true
  pinned="$({ helm template q "$chart"; helm template q "$chart" --values "${here}/../../quickstart/operator-values.yaml"; } \
    | grep -oE '/kubemoot/[a-z0-9-]+[:@]' | sed 's#^/kubemoot/##; s#[:@]$##' | sort -u)"
  placed=" ${QUICKSTART_COMPONENTS//|/ } ${QUICKSTART_NOT_LOADED} "
  unplaced=""
  for name in $pinned; do
    case "$placed" in *" ${name} "*) ;; *) unplaced="${unplaced} ${name}" ;; esac
  done
  # No container the quickstart's chart renders runs an image that is not loaded.
  runs="$(helm template q "$chart" --values "${here}/../../quickstart/operator-values.yaml" \
    | grep -E '^\s+(- )?image:' | grep -oE '/kubemoot/[a-z0-9-]+[:@]' | sed 's#^/kubemoot/##; s#[:@]$##' | sort -u)"
  notloaded=""
  for name in $runs; do
    case " ${QUICKSTART_NOT_LOADED} " in *" ${name} "*) notloaded="${notloaded} ${name}" ;; esac
  done
  check "the quickstart's rendered containers run no image left out of kind" "" "${notloaded# }"
  check "the quickstart's rendered containers were found" "yes" "$([ -n "$runs" ] && echo yes || echo no)"
  check "the chart pins no Kubemoot image that is in no list" "" "${unplaced# }"
  check "the chart's pinned images were found" "yes" "$([ -n "$pinned" ] && echo yes || echo no)"
else
  echo "skip the chart image check: helm is not installed"
fi

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
