#!/usr/bin/env bash
# Rule: recruitment-by-the-operator-only
# ADL: NEVER [recruitment-by-the-operator-only] a person or a service other than the operator creates or changes a Recruitment or an Agent a Recruitment seated, because the chart's ValidatingAdmissionPolicy admits them only from the operator's ServiceAccount and refuses when it cannot decide
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_chart_files over the recruitment policy template, judged by awk and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init recruitment-by-the-operator-only "${1:-}"

policy_path='operator/chart/kubemoot-operator/templates/recruitment-policy.yaml'

chart=""
if ! chart="$(arch_read_chart_files)"; then chart=""; fi
policy="$(grep -F "./${policy_path}:" <<<"${chart}" | sed -E 's/^[^:]+:[0-9]+://' || true)"
if [ -z "${policy}" ]; then
  for c in policy-fails-open policy-admits-others binding-does-not-deny; do
    arch_fail "${c}" "the chart holds no ${policy_path}, so nothing can be checked"
  done
  arch_done
  exit 0
fi

# doc_of <kind>: the lines of the document of the file that holds the kind (documents are cut at a --- line).
doc_of() {
  awk -v kind="$1" '
    /^---[[:space:]]*$/ { if (hit) print doc; doc = ""; hit = 0; next }
    { doc = doc $0 "\n" }
    $0 ~ "^kind:[[:space:]]*" kind "[[:space:]]*$" { hit = 1 }
    END { if (hit) printf "%s", doc }
  ' <<<"${policy}"
}
vap="$(doc_of ValidatingAdmissionPolicy)"
binding="$(doc_of ValidatingAdmissionPolicyBinding)"

# doc_name <document>: metadata.name, the first name two spaces in.
doc_name() { awk '/^  name:/ { sub(/^  name:[[:space:]]*/, ""); gsub(/["[:space:]]/, ""); print; exit }' <<<"$1"; }

# policy-fails-open: the policy sets failurePolicy to Fail.
if ! grep -qE '^[[:space:]]*failurePolicy:[[:space:]]*"?Fail"?[[:space:]]*$' <<<"${vap}"; then
  arch_fail policy-fails-open "the ValidatingAdmissionPolicy in ${policy_path} does not set failurePolicy to Fail"
fi

# policy-admits-others: the operator user is built from the release namespace and the chart's serviceAccountName, and a validation
# requires request.userInfo.username to equal it.
if ! grep -qE '[$]operatorUser[[:space:]]*:=[[:space:]]*printf[[:space:]]+"system:serviceaccount:%s:%s"[[:space:]]+\.Release\.Namespace[[:space:]]+\(include "[a-z.-]*serviceAccountName" \.\)' <<<"${policy}"; then
  arch_fail policy-admits-others "${policy_path} does not build the operator user from system:serviceaccount, the release namespace and the chart's serviceAccountName"
fi
if ! grep -qE 'expression:.*request\.userInfo\.username[[:space:]]*==.*[$]operatorUser' <<<"${vap}"; then
  arch_fail policy-admits-others "a validation of ${policy_path} does not require request.userInfo.username to equal the operator's ServiceAccount user"
fi

# binding-does-not-deny: the binding denies, and names the policy the file defines.
if ! grep -qE 'validationActions:.*"?Deny"?|^[[:space:]]*-[[:space:]]*"?Deny"?[[:space:]]*$' <<<"${binding}"; then
  arch_fail binding-does-not-deny "the ValidatingAdmissionPolicyBinding in ${policy_path} does not set validationActions to Deny"
elif [ -n "$(grep -iE "validationActions:.*(Warn|Audit)" <<<"${binding}" || true)" ]; then
  arch_fail binding-does-not-deny "the ValidatingAdmissionPolicyBinding in ${policy_path} sets validationActions to more than Deny"
fi
named="$(awk '/^  policyName:/ { sub(/^  policyName:[[:space:]]*/, ""); gsub(/["[:space:]]/, ""); print; exit }' <<<"${binding}")"
defined="$(doc_name "${vap}")"
if [ -z "${defined}" ] || [ "${named}" != "${defined}" ]; then
  arch_fail binding-does-not-deny "the binding in ${policy_path} names the policy '${named}', and the file defines '${defined}'"
fi
arch_done
