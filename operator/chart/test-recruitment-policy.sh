#!/usr/bin/env bash
# Render test for the recruitment policy: where the cluster serves ValidatingAdmissionPolicy, the chart renders
# a policy and a binding on Recruitment and Agent create and update that admit a Recruitment, or an Agent
# labelled kubemoot.ai/recruitment, only from the operator's ServiceAccount, with failurePolicy Fail and the
# Deny action; where it does not, it renders neither. Needs helm and yq. Run from anywhere:
# operator/chart/test-recruitment-policy.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
name=kubemoot-recruitments
vap=admissionregistration.k8s.io/v1/ValidatingAdmissionPolicy
served="$(helm template kubemoot-operator "$chart" --namespace kubemoot --api-versions "$vap")"
policy() { yq -N -o=json -I=0 "select(.kind == \"ValidatingAdmissionPolicy\" and .metadata.name == \"${name}\") | $1" <<<"$served"; }

[ "$(policy '.spec.failurePolicy')" = '"Fail"' ] || fail "the policy must have failurePolicy Fail"
[ "$(policy '.spec.matchConstraints.resourceRules[0].resources')" = '["recruitments","agents"]' ] || fail "the policy must match Recruitments and Agents, never the status subresource"
[ "$(policy '.spec.matchConstraints.resourceRules[0].operations')" = '["CREATE","UPDATE"]' ] || fail "the policy must match create and update"
[ "$(policy '.spec.validations[0].expression')" = "\"request.userInfo.username == 'system:serviceaccount:kubemoot:kubemoot-operator'\"" ] \
  || fail "the policy must admit the operator's ServiceAccount only"
case "$(policy '.spec.matchConditions[0].expression')" in *"kubemoot.ai/recruitment"*) ;; *) fail "the policy must apply to recruited Agents only";; esac
bound="$(yq -N 'select(.kind == "ValidatingAdmissionPolicyBinding" and .metadata.name == "'"${name}"'") | .spec.policyName + "/" + (.spec.validationActions | join(","))' <<<"$served")"
[ "$bound" = "${name}/Deny" ] || fail "the binding must name the policy and deny"

other="$(helm template kubemoot-operator "$chart" --namespace other --set serviceAccount.name=forming --api-versions "$vap")"
case "$(yq -N -o=json -I=0 'select(.kind == "ValidatingAdmissionPolicy" and .metadata.name == "'"${name}"'") | .spec.validations[0].expression' <<<"$other")" in
  *"system:serviceaccount:other:forming"*) ;; *) fail "the subject must follow the release namespace and the ServiceAccount name";;
esac

unserved="$(helm template kubemoot-operator "$chart" --namespace kubemoot)"
[ -z "$(yq -N 'select(.metadata.name == "'"${name}"'") | .kind' <<<"$unserved")" ] \
  || fail "a cluster that does not serve ValidatingAdmissionPolicy must get no policy and no binding"
echo "PASS: the recruitment policy admits only the operator, fails closed, and renders only where served"
