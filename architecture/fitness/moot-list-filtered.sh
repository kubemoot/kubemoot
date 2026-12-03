#!/usr/bin/env bash
# Rule: moot-list-filtered
# ADL: ASSERT [moot-list-filtered] the Moot list for a person never includes a Moot whose namespace they may not view: the operator's reports API lists a Moot only after a SubjectAccessReview as the caller allows get crews in its namespace, and the dashboard lists Moots only through that API
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init moot-list-filtered "${1:-}"
dir=operator/internal/controller
file="${dir}/report_moots.go"
body() { awk -v n="$1" '$0 ~ "^func (\\([^)]*\\) )?" n "\\(" {p=1} p {print} p && /^}/ {exit}' "${file}"; }
line_of() { grep -nF -- "$1" <<<"$2" | head -n 1 | cut -d: -f1; }
if [ ! -f "${file}" ]; then
  arch_fail "${file} is missing: nothing filters the Moot list"
else
  vis="$(body visibleMoots)"
  may="$(body mayViewNamespace)"
  srv="$(body serveMoots)"
  if [ -z "${vis}" ]; then arch_fail "${file} has no visibleMoots: the one place the list is built"; else
    check="$(line_of 'mayViewNamespace(' "${vis}")"
    add="$(line_of 'append(visible' "${vis}")"
    { [ -n "${check}" ] && [ -n "${add}" ] && [ "${check}" -lt "${add}" ]; } ||
      arch_fail "visibleMoots adds a Moot to the list before (or without) asking whether the caller may view its namespace (mayViewNamespace)"
  fi
  if [ -z "${may}" ]; then arch_fail "${file} has no mayViewNamespace: the per-namespace check"; else
    grep -qF 'Auth.Allowed(' <<<"${may}" || arch_fail "mayViewNamespace does not ask the authorizer as the caller (Auth.Allowed)"
    grep -qF "Resource: crewsResource" <<<"${may}" || arch_fail "mayViewNamespace does not check the right to get crews"
    grep -qF 'verbGet' <<<"${may}" || arch_fail "mayViewNamespace does not check the get verb"
    grep -qF 'Namespace: namespace' <<<"${may}" || arch_fail "mayViewNamespace does not check the Moot's own namespace"
  fi
  { [ -n "${srv}" ] && grep -qF 'visibleMoots(' <<<"${srv}"; } || arch_fail "serveMoots does not answer from visibleMoots"
fi
route="$(grep -F '"GET /moots"' "${dir}/report_server.go" 2>/dev/null | head -n 1)"
grep -qF 's.serveMoots' <<<"${route}" || arch_fail "the reports route GET /moots is missing or is not served by serveMoots: ${route:-no such route}"
# No other report code writes a Moot list.
others="$(grep -nHE 'kubemootv1alpha1\.MootList' "${dir}"/report_*.go 2>/dev/null | grep -v '_test\.go' | grep -v "^${file}:" || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "lists Moots outside the filtered list: ${line}"
done <<<"${others}"
# The dashboard lists Moots only through the reports API, as the person.
dash="$(grep -rnE "plural: 'moots'" dashboard/src --include='*.ts' --include='*.svelte' 2>/dev/null | grep -v -E '\.test\.ts' || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && ! grep -qF 'REPORTS_GROUP' <<<"${line}" && arch_fail "the dashboard lists moots outside the reports API (a cluster-wide grant people do not hold): ${line}"
done <<<"${dash}"
[ -n "${dash}" ] || arch_fail "the dashboard no longer lists Moots through the reports API"
arch_done
