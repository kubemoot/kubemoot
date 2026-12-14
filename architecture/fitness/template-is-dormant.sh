#!/usr/bin/env bash
# Rule: template-is-dormant
# ADL: NEVER [template-is-dormant] an Agent flagged spec.template runs: it gets no Deployment, Service or ConfigMap, offers no resume to the coordinator and counts as no crew's analyst
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the agent controller and the resume sync, judged by awk and grep over the bodies of three functions.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init template-is-dormant "${1:-}"

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# func_body <name regex> <case>: the Go function of the production code whose signature matches, from its func line to its closing
# brace at column 0. Fails the case and returns 1 when no such function is in the tree.
func_body() {
  local line file text body
  line="$(grep -E ":[0-9]+:func ($1)\\(" <<<"${code}" | head -n 1 || true)"
  file="$(sed -E 's/^(\.\/[^:]+):.*/\1/' <<<"${line}")"
  if [ -z "${line}" ]; then
    arch_fail "$2" "the function ${1} is not in the tree, so the case cannot be checked"
    return 1
  fi
  text="$(grep -F "${file}:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://')"
  body="$(SIG="func (${1})\\(" awk '$0 ~ ENVIRON["SIG"] { on = 1 } on { print } on && /^}/ { exit }' <<<"${text}")"
  FUNC_BODY="${body}"
  FUNC_FILE="${file#./}"
}

# skips_templates <body>: a line tests isTemplate and leaves a template out (a continue after a plain test, or a negated test that does not continue).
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

# builds-a-workload: Reconcile of the agent controller tests isTemplate, directly or through a function that does, and returns for a
# template before the first line that builds a workload (an ensure* or build* call).
if func_body '\(r \*AgentReconciler\) Reconcile' builds-a-workload; then
  reconcile="${FUNC_BODY}"
  names="$(awk '/^func / { name = $0; sub(/^func (\([^)]*\) )?/, "", name); sub(/\(.*/, "", name) } /isTemplate\(/ && name != "" { print name }' <<<"$(sed -E 's/^[^:]+:[0-9]+://' <<<"${code}")" | sort -u | paste -sd'|' -)"
  guard_pattern="isTemplate\\("
  [ -z "${names}" ] || guard_pattern="${guard_pattern}|\\.(${names})\\("
  guard_at="$(grep -nE "${guard_pattern}" <<<"${reconcile}" | head -n 1 | cut -d: -f1)"
  build_at="$(grep -nE '\.(ensure|build)[A-Z][A-Za-z]*\(' <<<"${reconcile}" | head -n 1 | cut -d: -f1)"
  if [ -z "${guard_at}" ]; then
    arch_fail builds-a-workload "Reconcile in ${FUNC_FILE} never tests isTemplate"
  elif [ -n "${build_at}" ] && [ "${build_at}" -lt "${guard_at}" ]; then
    arch_fail builds-a-workload "Reconcile in ${FUNC_FILE} reaches the code that builds a workload before it tests isTemplate"
  elif [ -z "$(sed -n "${guard_at},$((guard_at + 3))p" <<<"${reconcile}" | grep return || true)" ]; then
    arch_fail builds-a-workload "Reconcile in ${FUNC_FILE} tests isTemplate and does not return for a template"
  fi
fi

# resume-lists-a-template: compileCrewResumes skips an Agent that isTemplate.
if func_body '\(r \*AgentReconciler\) compileCrewResumes' resume-lists-a-template; then
  resumes="${FUNC_BODY}"
  skips_templates "${resumes}" ||
    arch_fail resume-lists-a-template "compileCrewResumes in ${FUNC_FILE} does not skip an Agent that isTemplate"
fi

# analyst-count-takes-a-template: crewHasAnalysts counts no analyst Agent that isTemplate.
if func_body '\(r \*AgentReconciler\) crewHasAnalysts' analyst-count-takes-a-template; then
  analysts="${FUNC_BODY}"
  skips_templates "${analysts}" ||
    arch_fail analyst-count-takes-a-template "crewHasAnalysts in ${FUNC_FILE} counts an analyst Agent that isTemplate"
fi
arch_done
