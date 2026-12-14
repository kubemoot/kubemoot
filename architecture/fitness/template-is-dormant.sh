#!/usr/bin/env bash
# Rule: template-is-dormant
# ADL: NEVER [template-is-dormant] an Agent flagged spec.template runs: it gets no Deployment, Service or ConfigMap, offers no resume to the coordinator and counts as no crew's analyst
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the operator Go sources, judged by awk and grep over the bodies of Reconcile, compileCrewResumes and crewHasAnalysts.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init template-is-dormant "${1:-}"

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# method_body <case> <method>: sets FUNC_BODY and FUNC_FILE to the AgentReconciler method, from its func line to the closing brace at
# column 0. Fails the case and returns 1 when the tree has no such method.
method_body() {
  local line
  line="$(grep -E ":[0-9]+:func \(r \*AgentReconciler\) $2\(" <<<"${code}" | head -n 1 || true)"
  if [ -z "${line}" ]; then
    arch_fail "$1" "AgentReconciler.$2 is not in the tree, so the case cannot be checked"
    return 1
  fi
  FUNC_FILE="${line%%:*}"
  FUNC_BODY="$(grep -F "${FUNC_FILE}:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' |
    awk -v sig="func (r *AgentReconciler) $2(" 'index($0, sig) == 1 { on = 1 } on { print } on && /^}/ { exit }')"
  FUNC_FILE="${FUNC_FILE#./}"
}

# skips_templates <body>: some line tests isTemplate and leaves a template out: a plain test followed by a continue, or a negated test
# that guards the work (not itself a continue).
skips_templates() {
  awk '
    { l[NR] = $0 }
    END {
      for (i = 1; i <= NR; i++) {
        if (l[i] !~ /isTemplate\(/) continue
        near = l[i] " " l[i + 1] " " l[i + 2]
        neg = (l[i] ~ /![[:space:]]*isTemplate\(/)
        if (!neg && near ~ /continue/) ok = 1
        if (neg && l[i] !~ /continue/) ok = 1
      }
      exit !ok
    }' <<<"$1"
}

# helpers_testing_template: the names of the production functions whose body tests isTemplate, joined by "|".
helpers_testing_template() {
  sed -E 's/^[^:]+:[0-9]+://' <<<"${code}" |
    awk '/^func / { name = $0; sub(/^func (\([^)]*\) )?/, "", name); sub(/\(.*/, "", name) } /isTemplate\(/ && name != "" && name != "isTemplate" { print name }' |
    sort -u | paste -sd'|' -
}

# builds-a-workload: Reconcile asks isTemplate, directly or through a helper that does, and returns for a template before the first
# line that builds a workload (an ensure* or build* call).
if method_body builds-a-workload Reconcile; then
  reconcile="${FUNC_BODY}"
  names="$(helpers_testing_template)"
  pattern='isTemplate\('
  [ -z "${names}" ] || pattern="${pattern}|\\.(${names})\\("
  guard_at="$(grep -nE "${pattern}" <<<"${reconcile}" | head -n 1 | cut -d: -f1)"
  build_at="$(grep -nE '\.(ensure|build)[A-Z][A-Za-z]*\(' <<<"${reconcile}" | head -n 1 | cut -d: -f1)"
  if [ -z "${guard_at}" ]; then
    arch_fail builds-a-workload "Reconcile in ${FUNC_FILE} never asks whether the Agent is a template"
  elif [ -n "${build_at}" ] && [ "${build_at}" -lt "${guard_at}" ]; then
    arch_fail builds-a-workload "Reconcile in ${FUNC_FILE} reaches the code that builds a workload (line ${build_at}) before it asks whether the Agent is a template (line ${guard_at})"
  elif [ -z "$(sed -n "${guard_at},$((guard_at + 3))p" <<<"${reconcile}" | grep return || true)" ]; then
    arch_fail builds-a-workload "Reconcile in ${FUNC_FILE} asks whether the Agent is a template and does not return for one"
  fi
fi

# resume-lists-a-template: compileCrewResumes skips an Agent that isTemplate.
if method_body resume-lists-a-template compileCrewResumes; then
  skips_templates "${FUNC_BODY}" ||
    arch_fail resume-lists-a-template "compileCrewResumes in ${FUNC_FILE} does not skip an Agent that isTemplate"
fi

# analyst-count-takes-a-template: crewHasAnalysts counts no analyst Agent that isTemplate.
if method_body analyst-count-takes-a-template crewHasAnalysts; then
  grep -qE 'isTemplate\(' <<<"${FUNC_BODY}" ||
    arch_fail analyst-count-takes-a-template "crewHasAnalysts in ${FUNC_FILE} counts an analyst Agent that isTemplate"
fi
arch_done
