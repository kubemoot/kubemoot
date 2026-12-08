#!/usr/bin/env bash
# Rule: placement-ready-without-leadership
# ADL: ASSERT [placement-ready-without-leadership] a placement service replica is Ready when the process is up and connected, never only while it leads, because Helm and Flux wait for every replica to be Ready and a standby that can never be Ready stalls an install or an upgrade: no @Readiness check in ServiceLifecycle.java reads Leadership or isLeader, and a rendered chart whose placement service Deployment has more than one replica routes to the leader by a Pod label instead, with the Service selector including kubemoot.ai/placement-role and the Deployment readinessProbe path /q/health/ready
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: awk over ServiceLifecycle.java, and helm template with yq over the chart (or a recorded render, rendered.yaml in the root, which is how the violation fixtures run offline).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init placement-ready-without-leadership "${1:-}"
chart=operator/chart/kubemoot-operator
source_file=placement-service/src/main/java/ai/kubemoot/placement/ServiceLifecycle.java
checked=0

# check_source: the body of every @Readiness class (from the annotation to the closing brace at four spaces) must not name leadership.
check_source() {
  local body
  checked=$((checked + 1))
  body="$(awk '/@Readiness/ { on = 1 } on { print } on && /^    }$/ { on = 0 }' "${source_file}")"
  [ -n "${body}" ] || arch_fail "${source_file} has no @Readiness check, so readiness is not defined"
  if grep -qiE 'isLeader|leadership' <<<"${body}"; then
    arch_fail "a @Readiness check in ${source_file} reads leadership, so a standby is never Ready and Helm and Flux stall: $(grep -iE 'isLeader|leadership' <<<"${body}" | head -n 1 | sed 's/^[[:space:]]*//')"
  fi
}

# check_render <file>: with more than one replica the Service routes by the role label and readiness is the plain health path.
check_render() {
  local file="$1" replicas selector path
  checked=$((checked + 1))
  replicas="$(yq -N 'select(.kind == "Deployment" and .metadata.labels."app.kubernetes.io/component" == "placement-service") | .spec.replicas' "${file}" 2>/dev/null | head -n 1)"
  case "${replicas}" in "" | null) arch_fail "the render has no placement service Deployment"; return ;; esac
  [ "${replicas}" -gt 1 ] 2>/dev/null || return 0
  selector="$(yq -N 'select(.kind == "Service" and .metadata.labels."app.kubernetes.io/component" == "placement-service") | .spec.selector."kubemoot.ai/placement-role"' "${file}" 2>/dev/null | head -n 1)"
  if [ -z "${selector}" ] || [ "${selector}" = null ]; then
    arch_fail "the placement service has ${replicas} replicas and its Service selector has no kubemoot.ai/placement-role label, so it can route to the leader only through readiness, which a standby can never pass"
  fi
  path="$(yq -N 'select(.kind == "Deployment" and .metadata.labels."app.kubernetes.io/component" == "placement-service") | .spec.template.spec.containers[0].readinessProbe.httpGet.path' "${file}" 2>/dev/null | head -n 1)"
  [ "${path}" = /q/health/ready ] ||
    arch_fail "the placement service readinessProbe path is '${path}', not /q/health/ready, with ${replicas} replicas"
}

[ ! -f "${source_file}" ] || check_source
if [ -s rendered.yaml ]; then
  check_render rendered.yaml
elif [ -d "${chart}" ]; then
  render="$(mktemp)"
  trap 'rm -f "${render}"' EXIT
  helm dependency build "${chart}" >/dev/null 2>&1 || arch_fail "helm could not build the chart's dependencies"
  helm template check "${chart}" >"${render}" || arch_fail "helm could not render the chart with its defaults"
  [ "${FAILURES}" -gt 0 ] || check_render "${render}"
fi
[ "${checked}" -gt 0 ] || arch_fail "neither ${source_file} nor a rendered chart is here, so nothing can be checked"
arch_done
