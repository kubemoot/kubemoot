#!/usr/bin/env bash
# tier: long
#
# End to end: Grok Build as a client of the crew liaison, with its model inside the cluster.
#
# Installs the pinned Grok Build release (checksum verified), gives it an isolated home whose only
# model is an OpenAI-compatible server in the cluster (no xAI key, no login, telemetry and every
# other call to xAI off), adds the liaison as its MCP server, and runs ONE headless question to a
# crew that exists:  grok -p ... --output-format streaming-json.  It then asserts on the stream
# what happened (the liaison's tools were called, get_answer until the ticket settled, a non-empty
# final answer that names the crew), never what the answer says. It fails when Grok Build cannot
# reach the liaison and when it never calls get_answer.
#
# Long tier: the crew deliberates for minutes and needs a model that can call tools, so it runs only
# in the Staging workflow (the grok-build job, under crew_smoke), never in the Short CI and never in the
# post-deploy Integration Test. It lives in test/e2e/, which run-shell-tests.sh does not search.
# The architecture rule grok-e2e-staging-only keeps all three true.
#
# Environment (each has a default read from the cluster with kubectl when it is unset):
#   LIAISON_URL       the liaison's MCP URL, such as http://<release>-liaison.<namespace>.svc/mcp
#   LIAISON_TOKEN     the liaison's bearer token, when the install needs one (docs/integrations/signing-in.md)
#   MODEL_BASE_URL    the OpenAI-compatible base URL of the model server, such as http://vllm.vllm:8000/v1
#   MODEL_NAME        the model's id on that server (default: the first id its /v1/models lists)
#   CREW              <namespace>/<crew> to ask (default: the first crew that is Ready)
#   QUESTION          what to ask it
#   GROK_E2E_TIMEOUT  seconds Grok Build may run, a reference value the cluster's time scale multiplies
#   GROK_DOWNLOAD_DIR where the verified binary is kept between runs (default: a temporary directory)
# Needs: curl, jq, timeout, sha256sum, and kubectl for any default above. Linux x86_64 only.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=test/e2e/lib-grok-build.sh
source "${here}/lib-grok-build.sh"
# shellcheck source=k8s/tests/lib-modelserver.sh
source "${here}/../../k8s/tests/lib-modelserver.sh"
# shellcheck source=k8s/tests/lib-timescale.sh
source "${here}/../../k8s/tests/lib-timescale.sh"

NAMESPACE="${NAMESPACE:-kubemoot}"
QUESTION="${QUESTION:-In one sentence, what does this crew do?}"
GROK_E2E_TIMEOUT="${GROK_E2E_TIMEOUT:-1500}"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
fail() { echo "grok-build: $*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || fail "missing tool: $1"; }
need curl; need jq; need timeout; need sha256sum
[ "$(uname -s)-$(uname -m)" = Linux-x86_64 ] || fail "the pinned binary is linux x86_64; this is $(uname -s)-$(uname -m)"

# What to ask and who answers.
if [ -z "${CREW:-}" ]; then
    need kubectl
    CREW="$(kubectl get crews -A -o json | jq -r '[.items[] | select(.status.ready == true and .status.phase == "Ready")][0] | select(. != null) | "\(.metadata.namespace)/\(.metadata.name)"')"
    [ -n "$CREW" ] || fail "no Ready crew to ask; set CREW=<namespace>/<crew>"
fi
case "$CREW" in */*) crew_ns="${CREW%%/*}"; crew="${CREW#*/}" ;; *) fail "CREW must be <namespace>/<crew>, got '${CREW}'" ;; esac

# Where the liaison is.
if [ -z "${LIAISON_URL:-}" ]; then
    need kubectl
    svc="$(kubectl -n "$NAMESPACE" get svc -o name | sed -n 's#^service/##; /-liaison$/p' | head -n 1)"
    [ -n "$svc" ] || fail "no *-liaison Service in namespace ${NAMESPACE}; set LIAISON_URL"
    LIAISON_URL="http://${svc}.${NAMESPACE}.svc/mcp"
fi

# Where the model is: a model server inside the cluster, so nothing leaves it.
if [ -z "${MODEL_BASE_URL:-}" ]; then
    need kubectl
    picked="$(kubectl get modelservers -A -o json | first_ready_server)"
    [ -n "$picked" ] || fail "no Ready ModelServer with an address; set MODEL_BASE_URL"
    read -r _ _ server_url _ <<<"$picked"
    MODEL_BASE_URL="${server_url%/}/v1"
fi
if [ -z "${MODEL_NAME:-}" ]; then
    MODEL_NAME="$(fetch_models_list "${MODEL_BASE_URL%/v1}" | jq -r '.data[0].id // empty')"
    [ -n "$MODEL_NAME" ] || fail "the model server at ${MODEL_BASE_URL} lists no model; set MODEL_NAME"
fi

# The wait measures the crew and its model, so the cluster's time scale multiplies it (1 without a cluster).
resolve_time_scale
scale_wait "$GROK_E2E_TIMEOUT" GROK_E2E_TIMEOUT

echo "== install grok ${GROK_PINNED_VERSION} (sha256 verified)"
download_dir="${GROK_DOWNLOAD_DIR:-${work}/download}"
mkdir -p "$download_dir"
grok="${download_dir}/grok-${GROK_PINNED_VERSION}-linux-x86_64"
grok_fetch "$GROK_PINNED_VERSION" "$GROK_PINNED_SHA256" "$grok"
[ "$("$grok" --version | awk '{print $2}')" = "$GROK_PINNED_VERSION" ] || fail "the binary does not report version ${GROK_PINNED_VERSION}"

echo "== configure: model ${MODEL_NAME} at ${MODEL_BASE_URL}; liaison ${LIAISON_URL}"
export GROK_HOME="${work}/home" HOME="${work}/home"
unset XAI_API_KEY GROK_CODE_XAI_API_KEY
grok_write_config "$GROK_HOME" "$MODEL_BASE_URL" "$MODEL_NAME"
mcp_args=(mcp add --transport http kubemoot "$LIAISON_URL")
[ -z "${LIAISON_TOKEN:-}" ] || mcp_args+=(--header "Authorization: Bearer ${LIAISON_TOKEN}")
"$grok" "${mcp_args[@]}" >/dev/null
"$grok" mcp doctor kubemoot || fail "Grok Build cannot reach the liaison at ${LIAISON_URL}"

echo "== ask ${crew_ns}/${crew} (at most ${GROK_E2E_TIMEOUT}s)"
prompt="Use the kubemoot tools. First call list_crews. Then call ask for the crew named ${crew} (namespace ${crew_ns}) with this question: ${QUESTION}
A crew takes minutes to answer, so ask returns a ticket. Call get_answer with that ticket again and again until its status is answered. Then reply with one short paragraph that names the crew and gives its answer."
stream="${work}/stream.jsonl"
rc=0
timeout "$GROK_E2E_TIMEOUT" "$grok" -p "$prompt" -m cluster --output-format streaming-json \
    --tools read_file --allow "MCPTool(kubemoot__*)" --max-turns 60 --no-auto-update >"$stream" 2>"${work}/stderr.txt" || rc=$?
echo "grok exited ${rc}; $(wc -l <"$stream") stream lines"
echo "== liaison calls"
grok_mcp_calls "$stream" | nl -ba || true

if ! grok_stream_check "$stream" "$crew"; then
    echo "--- grok stderr (tail)"; tail -n 20 "${work}/stderr.txt" || true
    echo "--- stream (event types)"; jq -r '.type' "$stream" 2>/dev/null | sort | uniq -c || true
    fail "the question to ${crew_ns}/${crew} did not end as a crew answered through the liaison"
fi
echo "PASS: ${crew_ns}/${crew} answered a Grok Build question through the liaison"
