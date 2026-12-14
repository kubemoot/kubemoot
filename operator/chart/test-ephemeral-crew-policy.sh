#!/usr/bin/env bash
# Render test for the ephemeral crew policy: where the cluster serves ValidatingAdmissionPolicy, the
# chart renders a policy and a binding on Crew create and update that admit an ephemeral Crew only from
# the operator's ServiceAccount, with failurePolicy Fail and the Deny action; where it does not, it renders
# neither. Needs helm and yq. Run from anywhere: operator/chart/test-ephemeral-crew-policy.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
vap=admissionregistration.k8s.io/v1/ValidatingAdmissionPolicy
served="$(helm template kubemoot-operator "$chart" --namespace kubemoot --api-versions "$vap")"
policy() { yq -N -o=json -I=0 "select(.kind == \"ValidatingAdmissionPolicy\" and .metadata.name == \"kubemoot-ephemeral-crews\") | $1" <<<"$served"; }

[ "$(policy '.spec.failurePolicy')" = '"Fail"' ] || fail "the policy must have failurePolicy Fail"
[ "$(policy '.spec.matchConstraints.resourceRules[0].resources')" = '["crews"]' ] || fail "the policy must match Crews"
[ "$(policy '.spec.matchConstraints.resourceRules[0].operations')" = '["CREATE","UPDATE"]' ] || fail "the policy must match create and update"
[ "$(policy '.spec.validations[0].expression')" = "\"request.userInfo.username == 'system:serviceaccount:kubemoot:kubemoot-operator'\"" ] \
  || fail "the policy must admit the operator's ServiceAccount only"
case "$(policy '.spec.matchConditions[0].expression')" in *"== 'ephemeral'"*) ;; *) fail "the policy must apply to ephemeral crews only";; esac
bound="$(yq -N 'select(.kind == "ValidatingAdmissionPolicyBinding" and .metadata.name == "kubemoot-ephemeral-crews") | .spec.policyName + "/" + (.spec.validationActions | join(","))' <<<"$served")"
[ "$bound" = 'kubemoot-ephemeral-crews/Deny' ] || fail "the binding must name the policy and deny"

other="$(helm template kubemoot-operator "$chart" --namespace other --set serviceAccount.name=forming --api-versions "$vap")"
case "$(yq -N -o=json -I=0 'select(.kind == "ValidatingAdmissionPolicy" and .metadata.name == "kubemoot-ephemeral-crews") | .spec.validations[0].expression' <<<"$other")" in
  *"system:serviceaccount:other:forming"*) ;; *) fail "the subject must follow the release namespace and the ServiceAccount name";;
esac

unserved="$(helm template kubemoot-operator "$chart" --namespace kubemoot)"
[ -z "$(yq -N 'select(.metadata.name == "kubemoot-ephemeral-crews") | .kind' <<<"$unserved")" ] \
  || fail "a cluster that does not serve ValidatingAdmissionPolicy must get no policy and no binding"
echo "PASS: the ephemeral crew policy admits only the operator, fails closed, and renders only where served"
