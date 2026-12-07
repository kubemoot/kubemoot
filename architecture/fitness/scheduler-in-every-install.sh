#!/usr/bin/env bash
# Rule: scheduler-in-every-install
# ADL: ASSERT [scheduler-in-every-install] the rendered chart always contains the placement service (its Deployment and its Service) and its KubemootConfig points every agent at it (defaults.scheduler.placementService is enabled with a URL), and the chart has no value that turns either off: placementService.enabled and placementService.agentsUse are not chart values, and rendering with them set to false changes nothing, and a render with kubemootConfig.create=false and no placementService.url fails with a message instead of leaving agents with no placement service
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: helm template and yq.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init scheduler-in-every-install "${1:-}"
# Engine: helm renders the chart (or a recorded render, rendered.yaml in the root, which is how the violation fixtures
# run offline) and yq reads it. With neither a chart nor a render there is nothing to check, which is a failure.
# Three things must hold of a render: the placement service's Deployment and Service are in it, and the KubemootConfig
# enables placementService with a URL, so every agent is pointed at it. On the real chart the render is also made with
# the two retired switches set to false, and must still hold; the chart's values must not carry either switch; and a render
# with kubemootConfig.create=false and no placementService.url must fail naming placementService.url (a fixture records a
# render that succeeded in that case as create-false.yaml).
chart=operator/chart/kubemoot-operator
values="${chart}/values.yaml"

# check_render <file> <label>: the three facts of one render.
check_render() {
  local file="$1" label="$2" kind n enabled url
  for kind in Deployment Service; do
    n="$(yq -N "select(.kind == \"${kind}\" and .metadata.labels.\"app.kubernetes.io/component\" == \"placement-service\") | .kind" "${file}" 2>/dev/null | grep -c .)"
    [ "${n}" -ge 1 ] || arch_fail "${label}: the render has no placement service ${kind}"
  done
  enabled="$(yq -N 'select(.kind == "KubemootConfig") | .spec.defaults.scheduler.placementService.enabled' "${file}" 2>/dev/null | head -n 1)"
  url="$(yq -N 'select(.kind == "KubemootConfig") | .spec.defaults.scheduler.placementService.url' "${file}" 2>/dev/null | head -n 1)"
  [ "${enabled}" = true ] || arch_fail "${label}: the KubemootConfig does not enable defaults.scheduler.placementService, so agents place without it"
  case "${url}" in "" | null) arch_fail "${label}: the KubemootConfig gives agents no placement service URL" ;; esac
}

# check_create_false: with the KubemootConfig left to the user and no URL, the chart must refuse to render.
check_create_false() {
  local out
  if [ -s create-false.yaml ]; then
    arch_fail "the chart rendered with kubemootConfig.create=false and no placementService.url, leaving agents no placement service"
  elif [ -d "${chart}" ]; then
    if out="$(helm template check "${chart}" --set kubemootConfig.create=false 2>&1)"; then
      arch_fail "the chart rendered with kubemootConfig.create=false and no placementService.url, leaving agents no placement service"
    else
      case "${out}" in *placementService.url*) ;; *) arch_fail "the render with kubemootConfig.create=false fails without naming placementService.url: ${out}" ;; esac
    fi
  fi
}

render="$(mktemp)"
off="$(mktemp)"
trap 'rm -f "${render}" "${off}"' EXIT
if [ -s rendered.yaml ]; then
  cp rendered.yaml "${render}"
  values=values.yaml
elif [ -d "${chart}" ]; then
  helm dependency build "${chart}" >/dev/null 2>&1 || arch_fail "helm could not build the chart's dependencies"
  helm template check "${chart}" >"${render}" || arch_fail "helm could not render the chart with its defaults"
  helm template check "${chart}" --set placementService.enabled=false --set placementService.agentsUse=false >"${off}" ||
    arch_fail "helm could not render the chart with the retired switches set"
else
  arch_fail "neither ${chart} nor a rendered.yaml is here, so nothing can be checked"
fi
if [ "${FAILURES}" -eq 0 ]; then
  check_render "${render}" "the default render"
  [ ! -s "${off}" ] || check_render "${off}" "the render with placementService.enabled and agentsUse set to false"
  check_create_false
  if [ -f "${values}" ]; then
    for key in enabled agentsUse; do
      [ "$(yq ".placementService | has(\"${key}\")" "${values}" 2>/dev/null)" != true ] ||
        arch_fail "${values} has placementService.${key}, a switch that turns the placement service or its use off"
    done
  elif [ "${values}" = "${chart}/values.yaml" ]; then
    arch_fail "${values} is missing, so the chart's values cannot be checked"
  fi
fi
arch_done
