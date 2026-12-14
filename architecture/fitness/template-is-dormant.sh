#!/usr/bin/env bash
# Rule: template-is-dormant
# ADL: NEVER [template-is-dormant] an Agent flagged spec.template runs: it gets no Deployment, Service or ConfigMap, offers no resume to the coordinator and counts as no crew's analyst
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the operator's controller package, with the bodies of Reconcile, compileCrewResumes and crewHasAnalysts cut out by awk and judged by awk and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init template-is-dormant "${1:-}"

ctl_re='^\./operator/internal/controller/[^:]+:[0-9]+:'

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi
# The controller package's production lines with the path and line number cut off.
ctl="$(grep -E "${ctl_re}" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true)"

# go_body <start-regex>: the lines of the Go function whose first line matches, up to its closing brace.
go_body() { AWK_RE="$1" awk '$0 ~ ENVIRON["AWK_RE"] { on = 1 } on { print } on && /^}/ { exit }' <<<"${ctl}"; }

# helpers: the names of the functions of the package that ask isTemplate, which a reconcile may call as its check.
helpers() {
  awk '/^func / { name = $0; sub(/^func (\([^)]*\) )?/, "", name); sub(/\(.*/, "", name) }
    /isTemplate\(/ && name != "" { print name }' <<<"${ctl}" | sort -u | paste -sd'|' -
}

# builds-a-workload: the reconcile asks, and returns, before any line that builds a Deployment, Service or ConfigMap.
reconcile="$(go_body '^func \(r \*AgentReconciler\) Reconcile\(')"
if [ -z "${reconcile}" ]; then
  arch_fail builds-a-workload "the Reconcile of AgentReconciler is not in operator/internal/controller, so the template check cannot be found"
else
  guard_re="(^|[^A-Za-z0-9_])($(helpers))\\("
  build_re='(desired|reconcile|ensure|build|apply|create|sync)[A-Za-z]*(Deployment|Service|ConfigMap)|appsv1\.Deployment|corev1\.(Service|ConfigMap)'
  verdict="$(AWK_G="${guard_re}" AWK_B="${build_re}" awk '
    { line[NR] = $0 }
    END {
      for (i = 1; i <= NR; i++) {
        if (!gi && line[i] ~ ENVIRON["AWK_G"]) { gi = i }
        if (!bi && line[i] ~ ENVIRON["AWK_B"]) { bi = i }
      }
      if (!gi) { print "no check of a template before the workload"; exit }
      for (i = gi; i <= gi + 3 && i <= NR; i++) { if (line[i] ~ /return/) { ret = 1 } }
      if (!ret) { print "the check of a template does not return"; exit }
      if (bi && bi < gi) { print "a workload is built before the check of a template: " line[bi] }
    }' <<<"${reconcile}")"
  [ -z "${verdict}" ] || arch_fail builds-a-workload "Reconcile of AgentReconciler: ${verdict}"
fi

# check-in-a-helper: a helper the reconcile calls before it builds anything is allowed, and the check above honors it.

# resume-lists-a-template: compileCrewResumes skips a template.
resumes="$(go_body '^func \(r \*AgentReconciler\) compileCrewResumes\(')"
if [ -z "${resumes}" ]; then
  arch_fail resume-lists-a-template "compileCrewResumes is not in operator/internal/controller, so the resumes cannot be checked"
elif [ "$(grep -cE 'isTemplate\(|\.Spec\.Template' <<<"${resumes}")" -eq 0 ]; then
  arch_fail resume-lists-a-template "compileCrewResumes does not skip an Agent that isTemplate, so the coordinator is offered a template as a specialist"
fi

# analyst-count-takes-a-template: crewHasAnalysts leaves a template out of the count.
analysts="$(go_body '^func \(r \*AgentReconciler\) crewHasAnalysts\(')"
if [ -z "${analysts}" ]; then
  arch_fail analyst-count-takes-a-template "crewHasAnalysts is not in operator/internal/controller, so the analyst count cannot be checked"
elif [ "$(grep -ciE 'isTemplate\(|\.Spec\.Template|liveAgents\(' <<<"${analysts}")" -eq 0 ]; then
  arch_fail analyst-count-takes-a-template "crewHasAnalysts counts an analyst Agent that isTemplate"
fi
arch_done
