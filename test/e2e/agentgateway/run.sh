#!/usr/bin/env bash
# tier: medium
#
# End to end for the tool gateway line: agentgateway in front, the Kubemoot gateway behind it as the one
# MCP backend. The conformance cases of operator/internal/gateway/gatewaytest against a running proxy, with
# the objects the renderer produces. A kind cluster, the Gateway API CRDs, agentgateway (the version and
# images the operator chart pins), the Kubemoot gateway (its bootJar, run by a digest-pinned JRE image), the
# "everything" MCP server, two agents with projected ServiceAccount tokens for the audience
# kubemoot-mcp-gateway.
#
# It checks what the unit-level suites cannot: that agentgateway accepts the rendered objects and gives the
# answers the renderer meant (an allowed call works through the proxy and the gateway, a tool outside the
# caller's list is refused and hidden from tools/list, no token, a garbage token, a wrong audience and an
# expired token are 401, a removed agent's still-valid token is refused once the render without it is
# applied), and what only the line has: that the gateway's tool port is closed to other pods, that the gateway
# verifies the token the proxy passes on and refuses a request without one,
# that the gateway's search meta-tool names only the verified caller's tools even when the client sends
# the caller header itself, and that a person's tool list is scoped the same way.
#
# Needs kind, kubectl, helm, jq, go, a JDK 25 for the gateway's bootJar. It makes its own kind cluster and a
# throwaway KUBECONFIG, and deletes the cluster when it ends, never touching the caller's context.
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

# KEEP_CLUSTER=1 leaves the cluster and its kubeconfig for a look; the caller deletes them.
cleanup() {
  if [ -n "${KEEP_CLUSTER:-}" ]; then echo "kept: KUBECONFIG=${KUBECONFIG} cluster=${cluster}"; return; fi
  kind delete cluster --name "${cluster}" >/dev/null 2>&1 || true; rm -rf "${work}"
}
trap cleanup EXIT

say() { echo "== $*"; }
check() { # name expected-pattern actual
  if grep -qE -- "$2" <<<"$3"; then echo "PASS $1"; else echo "FAIL $1: wanted /$2/, got: $3"; failures=$((failures + 1)); fi
}

say "cluster"
( cd "${root}/mcp-gateway" && ./gradlew bootJar -q --console=plain >/dev/null )
mkdir -p "${work}/jar"
# bootJar's output, not the plain library jar that a build leaves beside it.
boot="$(find "${root}/mcp-gateway/build/libs" -name 'mcp-gateway-*.jar' ! -name '*-plain.jar' | head -1)"
cp "${boot}" "${work}/jar/gateway.jar"
cat > "${work}/kind.yaml" <<KIND
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
- role: control-plane
  extraMounts:
  - {hostPath: ${work}/jar, containerPath: /jar, readOnly: true}
KIND
kind create cluster --name "${cluster}" --config "${work}/kind.yaml" --wait 120s >/dev/null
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
kubectl -n agw-test rollout status deploy/query --timeout=180s
for pod in crew-a/agent-one crew-b/agent-two agw-test/operator agw-test/stranger; do kubectl -n "${pod%%/*}" wait --for=condition=Ready "pod/${pod##*/}" --timeout=120s; done
# A token that lives its 10 minutes (the shortest the API server issues) is read now and tried again at the end.
mortal="$(kubectl -n crew-a create token agent-one --audience="${audience}" --duration=10m)"
mortal_at="$(date +%s)"

issuer="$(kubectl -n crew-a exec agent-one -- cat /var/run/secrets/mcp/token | cut -d. -f2 | tr '_-' '/+' | { read -r p; printf '%s%s' "$p" "$(printf '%*s' $(( (4 - ${#p} % 4) % 4 )) '' | tr ' ' '=')"; } | base64 -d | jq -r .iss)"
say "issuer ${issuer}"

render() { # [without]
  ( cd "${root}/operator" && env KUBEMOOT_RENDER_OUT="${work}/render.yaml" KUBEMOOT_RENDER_ISSUER="${issuer}" ${1:+KUBEMOOT_RENDER_WITHOUT=1} \
      go test ./internal/gateway/agentgateway -run TestWriteRenderedManifests -count=1 >/dev/null )
  kubectl apply -f "${work}/render.yaml" >/dev/null
}
render
# The gateway reads the caller list at its start and again when the file changes.
kubectl -n "${ns}" rollout restart deploy/crew >/dev/null
kubectl -n "${ns}" rollout status deploy/crew --timeout=240s
kubectl -n "${ns}" rollout status deploy/crew-jwks --timeout=120s
kubectl -n "${ns}" wait --for=condition=Programmed gateway/crew-tools --timeout=180s

say "the operator registers the server on the admin port"
admin() { kubectl -n "${ns}" exec "$1" -- curl -s -m 10 -o /dev/null -w '%{http_code}' "${@:2}"; }
registered=000
for _ in $(seq 1 60); do
  registered="$(kubectl -n "${ns}" exec operator -- curl -s -m 10 -o /dev/null -w '%{http_code}' -X POST http://crew.agw-test.svc:8081/admin/servers \
    -H 'Authorization: Bearer e2e-admin-token' -H 'content-type: application/json' \
    -d '{"name":"everything","url":"http://everything.tools.svc:3001/mcp","transport":"http"}' || true)"
  case "${registered}" in 2??) break ;; esac
  sleep 3
done
check "the admin port takes the registration from the operator pod" '^2' "${registered}"
for _ in $(seq 1 40); do
  listed="$(kubectl -n "${ns}" exec operator -- curl -s -m 10 http://crew.agw-test.svc:8081/admin/tools -H 'Authorization: Bearer e2e-admin-token' || true)"
  grep -q '"get-env"' <<<"${listed}" && break
  sleep 3
done

# call <ns> <pod> <token|-|@> <method> [params] [header]: the answer of one MCP request through the proxy.
call() {
  local pns="$1" pod="$2" tok="$3"; shift 3
  [ "${tok}" = "@" ] && tok="$(kubectl -n "${pns}" exec "${pod}" -- cat /var/run/secrets/mcp/token)"
  kubectl -n "${pns}" exec -i "${pod}" -- sh -s -- "${tok}" "$@" < "${here}/mcp.sh"
}
list='tools/list'
callp() { printf '{"name":"%s","arguments":%s}' "$1" "${2:-{\}}"; }
absent() { # name text: the text names no such tool
  if grep -qE -- "$2" <<<"$3"; then echo "FAIL $1: found $2"; failures=$((failures + 1)); else echo "PASS $1"; fi
}

# The proxy answers a valid token only once it holds the signing keys: wait for that state, then check.
for _ in $(seq 1 60); do
  grep -qE 'HTTP/[0-9.]+ 200' <<<"$(call crew-a agent-one @ "${list}" || true)" && break
  sleep 3
done

say "conformance"
check "an allowed call works through the proxy and the gateway" 'Echo: hi' "$(call crew-a agent-one @ tools/call "$(callp echo '{"message":"hi"}')")"
check "a tool outside the caller's list is refused" 'unknown|error|denied|40[0-9]' "$(call crew-a agent-one @ tools/call "$(callp get-env)")"
shown="$(call crew-a agent-one @ "${list}")"
check "tools/list shows the caller's tools" '"echo"' "${shown}"
check "tools/list says which server offers each tool" 'kubemoot.ai/server' "${shown}"
absent "tools/list hides the others" '"get-env"' "${shown}"
check "no token is refused" '401' "$(call crew-a agent-one - "${list}")"
check "a garbage token is refused" '401' "$(call crew-a agent-one not.a.token "${list}")"
other="$(kubectl -n crew-a create token agent-one --audience=https://kubernetes.default.svc)"
check "a token for another audience is refused" '401' "$(call crew-a agent-one "${other}" "${list}")"
short="$(kubectl -n crew-a create token agent-one --audience="${audience}" --duration=10m)"
check "an unexpired token works" 'HTTP/[0-9.]+ 200' "$(call crew-a agent-one "${short}" "${list}")"

say "the gateway admits nothing but the proxy"
check "a direct call from an agent's pod is blocked" '^000$' "$(kubectl -n crew-a exec agent-one -- curl -s -m 6 -o /dev/null -w '%{http_code}' http://crew.agw-test.svc:8080/tools || true)"
check "a direct call from another pod beside the gateway is blocked" '^000$' "$(admin stranger http://crew.agw-test.svc:8080/tools || true)"
check "the admin port is closed to a pod that is not the operator" '^000$' "$(admin stranger http://crew.agw-test.svc:8081/admin/tools || true)"

say "the gateway verifies every caller itself"
# A port-forward reaches the pod through the kubelet, around the NetworkPolicy, which is how a pod on a
# cluster whose CNI does not enforce it would reach the port.
kubectl -n "${ns}" port-forward deploy/crew 18080:8080 >"${work}/pf.log" 2>&1 &
pf=$!
trap 'kill "${pf}" 2>/dev/null || true; cleanup' EXIT
for _ in $(seq 1 30); do curl -s -m 2 -o /dev/null http://127.0.0.1:18080/actuator/health && break; sleep 1; done
direct() { curl -s -m 10 -o /dev/null -w '%{http_code}' "$@"; }
check "a request with no token is refused" '^401$' "$(direct http://127.0.0.1:18080/tools)"
check "a tool call with no token is refused" '^401$' "$(direct -X POST http://127.0.0.1:18080/tools/echo/call -H 'content-type: application/json' -d '{}')"
check "the MCP endpoint with no token is refused" '^401$' "$(direct -X POST http://127.0.0.1:18080/mcp -H 'content-type: application/json' -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}')"
check "the operator's admin token is let through" '^200$' "$(direct http://127.0.0.1:18080/tools -H 'Authorization: Bearer e2e-admin-token')"
check "a wrong token is not taken for the operator" '^401$' "$(direct http://127.0.0.1:18080/tools -H 'Authorization: Bearer not-the-token')"
check "a caller header without a token is refused" '^401$' "$(direct http://127.0.0.1:18080/tools -H 'x-kubemoot-caller: system:serviceaccount:crew-a:agent-one')"
own="$(kubectl -n crew-a exec agent-one -- cat /var/run/secrets/mcp/token)"
check "a caller's token is verified on the gateway itself" '^200$' "$(direct http://127.0.0.1:18080/tools -H "Authorization: Bearer ${own}")"
check "a tool outside the caller's list is refused on the gateway itself" '^403$' "$(direct -X POST http://127.0.0.1:18080/tools/get-env/call -H "Authorization: Bearer ${own}" -H 'content-type: application/json' -d '{}')"
kill "${pf}" 2>/dev/null || true

say "the search meta-tool names only the verified caller's tools"
found_one="$(call crew-a agent-one @ tools/call "$(callp search_tools '{"query":"environment"}')")"
check "a caller with echo finds it" 'echo' "${found_one}"
absent "a caller without get-env does not find it" 'get-env' "${found_one}"
spoof='x-kubemoot-caller: system:serviceaccount:crew-b:agent-two'
spoofed="$(call crew-a agent-one @ tools/call "$(callp search_tools '{"query":"environment"}')" "${spoof}")"
absent "a caller header sent by the client does not widen the search" 'get-env' "${spoofed}"
found_two="$(call crew-b agent-two @ tools/call "$(callp search_tools '{"query":"environment"}')")"
check "a caller with get-env finds it" 'get-env' "${found_two}"
absent "and does not find a tool it may not use" '"echo"' "${found_two}"

say "a person's tool list is scoped the same way"
person() { # token
  kubectl -n crew-a exec agent-one -- curl -s -m 20 -X POST http://crew-tools.agw-test.svc:8080/tools/for-caller \
    -H "Authorization: Bearer $1" -H 'content-type: application/json' -d '{"conversationId":"c1","principalId":"p1"}' -w ' HTTP/%{http_code}'
}
people="$(person "$(kubectl -n crew-a exec agent-one -- cat /var/run/secrets/mcp/token)")"
check "the list is read through the proxy with the token" 'HTTP/200' "${people}"
check "the person's list holds the caller's tools" '"echo"' "${people}"
absent "and not the others" 'get-env' "${people}"
check "the list is refused without a token" 'HTTP/401' "$(person none)"

say "two callers' sessions are two upstream sessions"
# agentgateway must not pool one upstream session across callers: the gateway binds a session to the caller
# that opened it and answers another caller's request on it with 403. Each of two callers opens its own session
# through the proxy over Streamable HTTP, and each must be a separate "MCP session opened" of the gateway, with no refusal.
sessions() { kubectl -n "${ns}" logs deploy/crew --tail=-1 | grep -c 'MCP session opened' || true; }
opened_before="$(sessions)"
one="$(call crew-a agent-one @ tools/call "$(callp echo '{"message":"one"}')")"
two="$(call crew-b agent-two @ tools/call "$(callp get-env)")"
check "the first caller's call works on its own session" 'Echo: one' "${one}"
check "the second caller's call works on its own session" 'result|PATH|content' "${two}"
absent "no caller's session was answered as another caller's" '403' "${one}${two}"
absent "the gateway refused no request for a session another caller opened" 'another caller opened' "$(kubectl -n "${ns}" logs deploy/crew --tail=-1)"
opened_after="$(sessions)"
if [ $(( opened_after - opened_before )) -ge 2 ]; then echo "PASS two callers opened two upstream sessions (${opened_before} to ${opened_after})"; else echo "FAIL two callers opened $(( opened_after - opened_before )) upstream sessions"; failures=$((failures + 1)); fi

say "resources and prompts are not a way around the tool list"
for method in resources/list prompts/list; do
  answer="$(call crew-a agent-one @ "${method}")"
  check "${method} is answered for a caller with a token" 'HTTP/[0-9.]+ 200|"result"' "${answer}"
  absent "${method} names no tool of another caller" 'get-env' "${answer}"
done
check "resources/list is refused with no token" '401' "$(call crew-a agent-one - resources/list)"
check "prompts/list is refused with no token" '401' "$(call crew-a agent-one - prompts/list)"
read_answer="$(call crew-a agent-one @ resources/read '{"uri":"file:///etc/passwd"}')"
absent "resources/read serves no file" 'root:' "${read_answer}"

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

say "an expired token is refused"
left=$(( mortal_at + 600 + 90 - $(date +%s) ))
[ "${left}" -gt 0 ] && { echo "waiting ${left}s for the 10 minute token to expire"; sleep "${left}"; }
check "an expired token is refused" '401' "$(call crew-a agent-one "${mortal}" "${list}")"

say "the signing keys are unreachable: the last keys held are kept"
# agentgateway's controller fetches the keys, keeps the last good set in a ConfigMap (jwks-store-*) and hands
# it to the proxy, so neither a restarted proxy nor a restarted controller needs the JWKS proxy to hold keys.
# With the JWKS proxy gone and both restarted, a token of the cluster issuer keeps working (the last known
# keys) and a token that key set does not vouch for is still refused.
b64url() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }
forge() { # a token with the claims the policy checks, signed by a key the cluster never issued
  local key="${work}/forged.pem" now head claims
  openssl genrsa -out "${key}" 2048 2>/dev/null
  now="$(date +%s)"
  head="$(printf '{"alg":"RS256","typ":"JWT","kid":"unknown-key"}' | b64url)"
  claims="$(printf '{"iss":"%s","aud":["%s"],"sub":"system:serviceaccount:crew-a:agent-one","iat":%s,"exp":%s}' "${issuer}" "${audience}" "${now}" "$((now + 600))" | b64url)"
  printf '%s.%s.%s' "${head}" "${claims}" "$(printf '%s.%s' "${head}" "${claims}" | openssl dgst -sha256 -sign "${key}" | b64url)"
}
kubectl -n "${ns}" scale deploy/crew-jwks --replicas=0 >/dev/null
kubectl -n "${ns}" wait --for=delete pod -l app.kubernetes.io/name=crew-jwks --timeout=120s >/dev/null
kubectl -n agentgateway-system delete pod --all --wait=true >/dev/null
kubectl -n agentgateway-system rollout status deploy/agentgateway --timeout=180s >/dev/null
kubectl -n "${ns}" delete pod -l kubemoot.ai/tool-proxy=crew --wait=true >/dev/null
kubectl -n "${ns}" wait --for=condition=Programmed gateway/crew-tools --timeout=120s >/dev/null || true
fresh="$(kubectl -n crew-a create token agent-one --audience="${audience}" --duration=10m)"
kept=""
for _ in $(seq 1 30); do
  kept="$(call crew-a agent-one "${fresh}" "${list}" || true)"
  grep -qE 'HTTP/[0-9.]+ 200' <<<"${kept}" && break
  sleep 3
done
check "the controller keeps the last keys in a ConfigMap" 'jwks-store' "$(kubectl -n agentgateway-system get cm -o name)"
check "a token of the cluster issuer keeps working while the keys are unreachable" 'HTTP/[0-9.]+ 200' "${kept}"
check "a garbage token is still refused while the keys cannot be read" '401' "$(call crew-a agent-one not.a.token "${list}")"
check "a token signed by an unknown key is refused while the keys cannot be read" '401' "$(call crew-a agent-one "$(forge)" "${list}")"
kubectl -n "${ns}" scale deploy/crew-jwks --replicas=1 >/dev/null
kubectl -n "${ns}" rollout status deploy/crew-jwks --timeout=120s >/dev/null
reopened=""
for _ in $(seq 1 90); do
  reopened="$(call crew-a agent-one "${fresh}" "${list}" || true)"
  grep -qE 'HTTP/[0-9.]+ 200' <<<"${reopened}" && break
  sleep 5
done
check "the same token works once the keys are reachable again" 'HTTP/[0-9.]+ 200' "${reopened}"

echo "failures: ${failures}"
[ "${failures}" -eq 0 ]
