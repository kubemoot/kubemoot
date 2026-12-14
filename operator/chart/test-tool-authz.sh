#!/usr/bin/env bash
# Render tests for per-call tool authorization (toolGateway.enabled): off it renders nothing of it,
# on it installs agentgateway pinned by digest, turns the operator's renderer on, and gives the
# operator the bind right on the one role the JWKS proxy needs and no other.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
render() { helm template kubemoot-operator "$chart" --namespace kubemoot "$@"; }
digest='@sha256:[0-9a-f]{64}'
bind_role=kubemoot-operator-tool-authz-bind

off="$(render)"
grep -q -e '--tool-authz-jwks-image' <<<"$off" && fail "the operator is told to authorize tool calls with the feature off"
grep -q "$bind_role" <<<"$off" && fail "the bind role is rendered with the feature off"
grep -q 'cr.agentgateway.dev' <<<"$off" && fail "agentgateway is installed with the feature off"

on="$(render --set toolGateway.enabled=true)"
grep -qE -e "--tool-authz-jwks-image=registry.k8s.io/kubectl$digest" <<<"$on" || fail "the operator is not given the digest-pinned JWKS proxy image"
grep -q -e '--tool-authz-issuer' <<<"$on" && fail "an issuer flag is rendered with no issuer set"
grep -qE "image: \"cr.agentgateway.dev/controller:v[0-9.]+$digest\"" <<<"$on" || fail "the agentgateway controller image is not pinned by digest"
grep -qE "value: \"v[0-9.]+$digest\"" <<<"$on" || fail "the agentgateway proxy image is not pinned by digest"
[ "$(yq -N 'select(.kind == "Deployment" and .metadata.name == "agentgateway") | .spec.template.spec.containers[0].resources.limits.memory' <<<"$on")" != "null" ] \
  || fail "the agentgateway controller has no memory limit"
[ "$(yq -N 'select(.kind == "CustomResourceDefinition" and .metadata.name == "agentgatewaypolicies.agentgateway.dev") | .metadata.name' <<<"$on")" = agentgatewaypolicies.agentgateway.dev ] \
  || fail "agentgateway's CRDs are not installed with the feature on"

[ "$(yq -N -o=json -I=0 "select(.kind == \"ClusterRole\" and .metadata.name == \"$bind_role\") | .rules" <<<"$on")" \
  = '[{"apiGroups":["rbac.authorization.k8s.io"],"resources":["clusterroles"],"verbs":["bind"],"resourceNames":["system:service-account-issuer-discovery"]}]' ] \
  || fail "the bind role is not exactly one bind right on system:service-account-issuer-discovery"
[ "$(yq -N "select(.kind == \"ClusterRoleBinding\" and .metadata.name == \"$bind_role\") | .subjects[0].name" <<<"$on")" = kubemoot-operator ] \
  || fail "the bind role is not bound to the operator"
[ -z "$(yq -N 'select(.kind == "ClusterRole" and .metadata.name == "kubemoot-operator-manager") | .rules[] | select(.verbs[] == "bind") | .verbs[]' <<<"$on")" ] \
  || fail "the manager role holds a bind right"

grep -q -e '--tool-authz-issuer=https://issuer.example' <<<"$(render --set toolGateway.enabled=true --set toolGateway.issuer=https://issuer.example)" \
  || fail "toolGateway.issuer is not passed to the operator"
echo "PASS: tool authorization render tests"
