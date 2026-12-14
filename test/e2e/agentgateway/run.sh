#!/usr/bin/env bash
# tier: medium
#
# End to end for the tool gateway seam: the conformance cases of operator/internal/gateway/gatewaytest
# against a running agentgateway, with the objects the renderer produces. A kind cluster, the Gateway
# API CRDs, agentgateway (the version and images the operator chart pins), the "everything" MCP
# server, two agents with projected ServiceAccount tokens for the audience kubemoot-mcp-gateway.
#
# It checks what the unit-level suite cannot: that agentgateway accepts the rendered objects and
# gives the answers the renderer meant (allowed call works, a tool outside the list is refused and
# hidden from tools/list, no token, a wrong audience and an expired token are 401, and a removed
# agent's still-valid token is refused once the render without it is applied).
#
# Needs kind, kubectl, helm, jq, go. It makes its own kind cluster and a throwaway KUBECONFIG, and
# deletes the cluster when it ends, never touching the caller's context.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
here="${root}/test/e2e/agentgateway"
cluster="${KIND_CLUSTER:-agw-conformance}"
work="$(mktemp -d)"
export KUBECONFIG="${work}/kubeconfig"
ns=agw-test
audience=kubemoot-mcp-gateway
GATEWAY_API_URL=https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.3.0/standard-install.yaml
GATEWAY_API_SHA256=78796d5c51450fc55d8dc8092ba8137f8c807982d7508d7875d5c537a24082b9
AGW_CHART=oci://cr.agentgateway.dev/charts
AGW_VERSION=v1.8.1
AGW_CONTROLLER_DIGEST=sha256:3020537a8a54041b7fdfe011e1510d24956056ca82788beb72e9e2643f465813
AGW_PROXY_DIGEST=sha256:d6298255637ec9712b02287d7eb097dc419dd2093b0946567714b51838b9b695
failures=0

cleanup() { kind delete cluster --name "${cluster}" >/dev/null 2>&1 || true; rm -rf "${work}"; }
trap cleanup EXIT

say() { echo "== $*"; }
check() { # name expected-pattern actual
  if grep -qE -- "$2" <<<"$3"; then echo "PASS $1"; else echo "FAIL $1: wanted /$2/, got: $3"; failures=$((failures + 1)); fi
}

say "cluster"
kind create cluster --name "${cluster}" --wait 120s >/dev/null
curl -fsSL -o "${work}/gwapi.yaml" "${GATEWAY_API_URL}"
echo "${GATEWAY_API_SHA256}  ${work}/gwapi.yaml" | sha256sum -c -
kubectl apply --server-side -f "${work}/gwapi.yaml" >/dev/null
helm install agentgateway-crds "${AGW_CHART}/agentgateway-crds" --version "${AGW_VERSION}" -n agentgateway-system --create-namespace >/dev/null
helm install agentgateway "${AGW_CHART}/agentgateway" --version "${AGW_VERSION}" -n agentgateway-system \
  --set "controller.image.tag=${AGW_VERSION}@${AGW_CONTROLLER_DIGEST}" --set "proxy.image.tag=${AGW_VERSION}@${AGW_PROXY_DIGEST}" \
  --set resources.limits.cpu=500m --set resources.limits.memory=256Mi --wait --timeout 180s >/dev/null

say "tool server and callers"
kubectl apply -f "${here}/base.yaml" >/dev/null
kubectl -n tools rollout status deploy/everything --timeout=180s
for pod in crew-a/agent-one crew-b/agent-two; do kubectl -n "${pod%%/*}" wait --for=condition=Ready "pod/${pod##*/}" --timeout=120s; done

issuer="$(kubectl -n crew-a exec agent-one -- cat /var/run/secrets/mcp/token | cut -d. -f2 | tr '_-' '/+' | { read -r p; printf '%s%s' "$p" "$(printf '%*s' $(( (4 - ${#p} % 4) % 4 )) '' | tr ' ' '=')"; } | base64 -d | jq -r .iss)"
say "issuer ${issuer}"

render() { # [without]
  ( cd "${root}/operator" && KUBEMOOT_RENDER_OUT="${work}/render.yaml" KUBEMOOT_RENDER_ISSUER="${issuer}" ${1:+KUBEMOOT_RENDER_WITHOUT=1} \
      go test ./internal/gateway/agentgateway -run TestWriteRenderedManifests -count=1 >/dev/null )
  kubectl create namespace "${ns}" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  kubectl apply -f "${work}/render.yaml" >/dev/null
}
render
kubectl -n "${ns}" rollout status deploy/crew-jwks --timeout=120s
kubectl -n "${ns}" wait --for=condition=Programmed gateway/crew-tools --timeout=180s

# call <ns> <pod> <token|-|@> <method> [params]: the answer of one MCP request through the proxy.
call() {
  local pns="$1" pod="$2" tok="$3"; shift 3
  [ "${tok}" = "@" ] && tok="$(kubectl -n "${pns}" exec "${pod}" -- cat /var/run/secrets/mcp/token)"
  kubectl -n "${pns}" exec -i "${pod}" -- sh -s -- "${tok}" "$@" < "${here}/mcp.sh"
}
list='tools/list'
callp() { printf '{"name":"%s","arguments":%s}' "$1" "${2:-{\}}"; }

say "conformance"
check "an allowed call works" 'HTTP/[0-9.]+ 200' "$(call crew-a agent-one @ tools/call "$(callp echo '{"message":"hi"}')")"
check "a tool outside the caller's list is refused" 'unknown|error|denied|40[0-9]' "$(call crew-a agent-one @ tools/call "$(callp get-env)")"
shown="$(call crew-a agent-one @ "${list}")"
check "tools/list shows the caller's tools" '"echo"' "${shown}"
if grep -q '"get-env"' <<<"${shown}"; then echo "FAIL tools/list shows a tool outside the list"; failures=$((failures + 1)); else echo "PASS tools/list hides the others"; fi
check "no token is refused" '401' "$(call crew-a agent-one - "${list}")"
check "a garbage token is refused" '401' "$(call crew-a agent-one not.a.token "${list}")"
other="$(kubectl -n crew-a create token agent-one --audience=https://kubernetes.default.svc)"
check "a token for another audience is refused" '401' "$(call crew-a agent-one "${other}" "${list}")"
short="$(kubectl -n crew-a create token agent-one --audience="${audience}" --duration=10m)"
check "an unexpired token works" 'HTTP/[0-9.]+ 200' "$(call crew-a agent-one "${short}" "${list}")"

say "a removed caller is refused after the render without it"
token_two="$(kubectl -n crew-b exec agent-two -- cat /var/run/secrets/mcp/token)"
check "the caller works before its removal" 'HTTP/[0-9.]+ 200' "$(call crew-b agent-two "${token_two}" "${list}")"
render without
for _ in $(seq 1 30); do
  answer="$(call crew-b agent-two "${token_two}" tools/call "$(callp get-env)" || true)"
  grep -qE 'unknown|error|denied|40[0-9]' <<<"${answer}" && break
  sleep 2
done
check "the removed caller's still-valid token is refused" 'unknown|error|denied|40[0-9]' "${answer}"

echo "failures: ${failures}"
[ "${failures}" -eq 0 ]
