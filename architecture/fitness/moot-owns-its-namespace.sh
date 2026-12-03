#!/usr/bin/env bash
# Rule: moot-owns-its-namespace
# ADL: ASSERT [moot-owns-its-namespace] deleting a Moot never deletes a namespace it did not create or adopt on purpose: the operator deletes a namespace only when app.kubernetes.io/managed-by=kubemoot and kubemoot.ai/moot=<this Moot's name> are both on it, never a system namespace or its own, and never a namespace a default Moot merely uses (a default Moot sets the moot label only and never adoptNamespace)
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init moot-owns-its-namespace "${1:-}"
dir=operator/internal/controller
file="${dir}/moot_namespace.go"
# body <name>: the source of a top-level function, from its signature to its closing brace.
body() { awk -v n="$1" '$0 ~ "^func (\\([^)]*\\) )?" n "\\(" {p=1} p {print} p && /^}/ {exit}' "${file}"; }
# line_of <text> <body>: the first line number in body that holds text, empty when none.
line_of() { grep -nF -- "$1" <<<"$2" | head -n 1 | cut -d: -f1; }
if [ ! -f "${file}" ]; then
  arch_fail "${file} is missing: nothing says when a Moot may delete a namespace"
else
  del="$(body deleteNamespace)"
  own="$(body ownsNamespaceLabels)"
  if [ -z "${del}" ]; then arch_fail "${file} has no deleteNamespace: the one place a Moot deletes its namespace"; else
    check="$(line_of 'ownsNamespaceLabels(' "${del}")"
    gone="$(line_of '.Delete(' "${del}")"
    [ -n "${gone}" ] || arch_fail "deleteNamespace never deletes: the rule has nothing to guard"
    { [ -n "${check}" ] && { [ -z "${gone}" ] || [ "${check}" -lt "${gone}" ]; }; } ||
      arch_fail "deleteNamespace deletes a namespace without first checking that both ownership labels name this Moot (ownsNamespaceLabels)"
    grep -qF 'isProtectedNamespace(' <<<"${del}" || arch_fail "deleteNamespace does not refuse a system namespace or the operator's own (isProtectedNamespace)"
    grep -qF 'MootNamespaceUsed' <<<"${del}" || arch_fail "deleteNamespace does not refuse a namespace the Moot only uses (a default Moot never deletes its namespace)"
  fi
  if [ -z "${own}" ]; then arch_fail "${file} has no ownsNamespaceLabels: the test of both labels"; else
    grep -qF 'labelManagedBy' <<<"${own}" || arch_fail "ownsNamespaceLabels does not check the app.kubernetes.io/managed-by label"
    grep -qF 'MootNamespaceLabel' <<<"${own}" || arch_fail "ownsNamespaceLabels does not check the kubemoot.ai/moot label"
    grep -qF 'mootNamespaceManagedBy' <<<"${own}" || arch_fail "ownsNamespaceLabels does not require managed-by to be kubemoot"
    grep -qE '(==|!=) *mootName' <<<"${own}" || arch_fail "ownsNamespaceLabels does not compare the moot label with this Moot's name"
  fi
fi
# A default Moot uses its namespace: it labels it for the Moot only, never with managed-by, and never adopts.
if [ -f "${file}" ]; then
  use="$(body useNamespace)"
  if [ -z "${use}" ]; then arch_fail "${file} has no useNamespace: what a default Moot does with the namespace its crews are in"; else
    grep -qE 'labelManagedBy|mootNamespaceManagedBy|markMootNamespace\(' <<<"${use}" &&
      arch_fail "useNamespace sets the managed-by label (or both ownership labels): a default Moot would then delete its namespace"
    grep -qF 'MootNamespaceLabel' <<<"${use}" || arch_fail "useNamespace does not label the namespace with the Moot's name"
  fi
fi
dflt="${dir}/moot_default.go"
if [ ! -f "${dflt}" ]; then arch_fail "${dflt} is missing: the default Moot cannot be checked"; else
  made="$(awk '/^func defaultMoot\(/ {p=1} p {print} p && /^}/ {exit}' "${dflt}")"
  [ -n "${made}" ] || arch_fail "${dflt} has no defaultMoot"
  grep -qF 'AdoptNamespace' <<<"${made}" && arch_fail "the default Moot sets adoptNamespace: only an explicit adoptNamespace may have a Moot delete a namespace that existed"
fi
# No other file of the Moot controller deletes a namespace: the one place is the one rule.
others="$(grep -nHE '\.Delete\(ctx, (&?ns\b|&?namespace\b|&corev1\.Namespace)' "${dir}"/moot_*.go 2>/dev/null | grep -v '_test\.go' | grep -v "^${file}:" || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "deletes a namespace outside deleteNamespace: ${line}"
done <<<"${others}"
arch_done
