#!/usr/bin/env bash
# Kubemoot quickstart: from an empty cluster to a crew answering a question.
#
# Installs NATS, a CPU Ollama, the operator chart (which runs the placement service) with a
# ModelServer for that Ollama and one model in the cluster's catalog, and the two-agent "hello"
# crew; then asks the crew one question, prints the answer and the server each model call was
# placed on, and fails when a call was not placed by the scheduler (check-placement.sh). The crew ships no Models: the operator
# downloads the catalog model onto the server and the scheduler binds the agents to it.
# The same script is what CI runs (.github/workflows/quickstart.yaml), so the README
# and the test cannot drift apart.
#
# Requires: kubectl, helm, python3, and kind only when it makes a new cluster.
#
# Where it installs. It reads your kubeconfig, lists your contexts and asks: a new kind
# cluster (the default, and the only choice when you have no contexts), or one of your
# existing contexts. It never installs into a context you did not choose. Without a
# terminal, say it with a flag:
#   --new-kind          make a new kind cluster (QUICKSTART_NEW_KIND=1)
#   --context NAME      install into that existing context (QUICKSTART_CONTEXT=NAME)
#   --kind-name NAME    the new cluster's name (QUICKSTART_KIND_NAME, default kubemoot)
#   --rerun             go on into an install this quickstart recorded (QUICKSTART_RERUN=1)
# Memory. Before it changes anything it reads the free memory (Linux, macOS, WSL; inside WSL the
# WSL VM's limit counts), or the allocatable memory of an existing context's nodes, and stops with
# what is free, what is needed and what to do when it is below the minimum named in target.sh.
#
# It refuses when the context is unreachable, when Kubemoot is already installed there, or
# when the cluster lacks what the quickstart needs (it names what). What it creates is
# recorded in a state file under your config directory, which uninstall.sh reads to remove
# exactly that. Your current kubectl context is not changed by the install.
#
# Environment (all optional):
#   KUBEMOOT_CHART          chart to install. A local path in a checkout, or the OCI
#                           reference of a release (default: the published chart).
#   KUBEMOOT_CHART_VERSION  chart version when installing from OCI. Default: the release
#                           this checkout belongs to, read from its git tag
#                           (chart-version.sh); refused when the quickstart files
#                           changed after that release, because they may not match it.
#   KUBEMOOT_IMAGE_TAG      tag for locally built images already loaded into the
#                           cluster (CI: "ci"). Unset means the chart's released images.
#   QUICKSTART_MODEL        Ollama model for the catalog (default: the one in
#                           operator-values.yaml).
#   QUESTION                what to ask (default: the capital of France).
#   EXPECT                  substring the answer must contain (default: Paris).
#   READY_TIMEOUT           safety net in seconds for each readiness wait (default 900).
#   ASK_TIMEOUT             safety net for the discussion (default 15m).
#
# The CloudNativePG chart the quickstart installs (its operator is 1.30.x).
CNPG_CHART_VERSION="${CNPG_CHART_VERSION:-0.29.2}"

# Every wait below polls a Kubernetes status field; the timeouts only stop a run that
# is never going to finish.
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
KUBEMOOT_CHART="${KUBEMOOT_CHART:-oci://ghcr.io/kubemoot/charts/kubemoot-operator}"
KUBEMOOT_CHART_VERSION="${KUBEMOOT_CHART_VERSION:-}"
KUBEMOOT_IMAGE_TAG="${KUBEMOOT_IMAGE_TAG:-}"
QUICKSTART_MODEL="${QUICKSTART_MODEL:-}"
QUESTION="${QUESTION:-What is the capital of France? Answer in one sentence.}"
EXPECT="${EXPECT:-Paris}"
READY_TIMEOUT="${READY_TIMEOUT:-900}"
ASK_TIMEOUT="${ASK_TIMEOUT:-15m}"
CREW=hello
CREW_NS=hello
REQ_CONTEXT="${QUICKSTART_CONTEXT:-}"
REQ_NEW_KIND="${QUICKSTART_NEW_KIND:-}"
KIND_NAME="${QUICKSTART_KIND_NAME:-kubemoot}"
REQ_RERUN="${QUICKSTART_RERUN:-}"
case "$REQ_NEW_KIND" in 0 | false | no) REQ_NEW_KIND="" ;; esac

usage() {
  sed -n '/^# Where it installs/,/^# exactly that/p' "$0" | sed 's/^# \{0,1\}//'
  exit "${1:-2}"
}
while [ $# -gt 0 ]; do
  case "$1" in
    --new-kind) REQ_NEW_KIND=1; shift ;;
    --rerun) REQ_RERUN=1; shift ;;
    --context | --kind-name)
      [ $# -ge 2 ] || { echo "quickstart: $1 needs a value" >&2; usage 2; }
      if [ "$1" = --context ]; then REQ_CONTEXT="$2"; else KIND_NAME="$2"; fi
      shift 2 ;;
    --context=*) REQ_CONTEXT="${1#*=}"; shift ;;
    --kind-name=*) KIND_NAME="${1#*=}"; shift ;;
    -h | --help) usage 0 ;;
    *) echo "quickstart: unknown argument $1" >&2; usage 2 ;;
  esac
done

need() { command -v "$1" >/dev/null 2>&1 || { echo "quickstart: missing tool: $1" >&2; exit 2; }; }
need kubectl; need helm; need python3

# shellcheck source-path=SCRIPTDIR source=chart-version.sh
source "$HERE/chart-version.sh"
# shellcheck source-path=SCRIPTDIR source=target.sh
source "$HERE/target.sh"

step() { printf '\n== %s ==\n' "$*"; }

# wait_for LABEL SECONDS COMMAND...: poll COMMAND until it prints "true".
wait_for() {
  local label="$1" budget="$2"; shift 2
  local deadline=$(( $(date +%s) + budget ))
  until [ "$("$@" 2>/dev/null)" = "true" ]; do
    if [ "$(date +%s)" -gt "$deadline" ]; then
      echo "quickstart: $label not ready after ${budget}s" >&2
      return 1
    fi
    sleep 5
  done
  echo "$label ready"
}

# A published chart must be the one these manifests were written for.
if [ -z "$KUBEMOOT_CHART_VERSION" ] && [[ "$KUBEMOOT_CHART" == oci://* ]]; then
  KUBEMOOT_CHART_VERSION="$(release_chart_version "$HERE")" || {
    echo "quickstart: cannot choose the chart version that matches these manifests" >&2
    exit 2
  }
  echo "chart version $KUBEMOOT_CHART_VERSION (the release this checkout belongs to)"
fi

step "Target cluster"
QS_TMP="$(mktemp -d)"
trap 'rm -rf "$QS_TMP"' EXIT
qs_choose_target
if [ "$TARGET_MODE" = new ]; then
  need kind
  qs_prepare_kind "$KIND_NAME"
  TARGET_CONTEXT="kind-$KIND_NAME"
else
  qs_preflight "$TARGET_CONTEXT"
fi
# Before the first change: is there room for the install?
qs_check_memory "$TARGET_MODE" "$TARGET_CONTEXT"
# The record comes before the first change, so an install that stops half way can still be removed.
STATE_FILE="$(qs_state_file "$TARGET_CONTEXT")"
if [ -e "$STATE_FILE" ]; then qs_state_validate "$STATE_FILE"; fi
qs_state_set_once "$STATE_FILE" context "$TARGET_CONTEXT"
if [ "$TARGET_MODE" = new ]; then
  qs_state_set_once "$STATE_FILE" cluster_created true
  qs_state_set_once "$STATE_FILE" kind_name "$KIND_NAME"
  kind create cluster --name "$KIND_NAME" --wait 5m
else
  qs_state_set_once "$STATE_FILE" cluster_created false
fi
qs_pin_context "$TARGET_CONTEXT"
qs_record_fingerprint "$STATE_FILE"
for ns in kubemoot nats ollama cnpg-system "$CREW_NS"; do qs_track_namespace "$ns"; done
qs_state_add "$STATE_FILE" moot "$CREW_NS"
qs_state_add "$STATE_FILE" crd_group kubemoot.ai
qs_state_add "$STATE_FILE" secret kubemoot/kubemoot-nats-trust
qs_state_add "$STATE_FILE" manifest ollama.yaml
qs_track_release nats nats
qs_track_release cnpg cnpg-system
qs_track_release kubemoot-operator kubemoot
printf 'cluster %s (state recorded in %s)\n' "$TARGET_CONTEXT" "$STATE_FILE"
kubectl get nodes -o custom-columns='NODE:.metadata.name,CPU:.status.allocatable.cpu,MEMORY:.status.allocatable.memory'

step "1/6 NATS JetStream (release nats, namespace nats), with the operator's trust"
nats_chart_dir="$QS_TMP/nats"
mkdir -p "$nats_chart_dir"
# The operator signs one NATS account per namespace, and the server must trust the operator before it
# starts. "bus-init" makes the trust: the seeds go into a Secret for the operator, the public half into
# values for the NATS chart. A rerun keeps the trust that exists, so the accounts of an earlier run stay valid.
kubectl create namespace kubemoot --dry-run=client -o yaml | kubectl apply -f - >/dev/null
trust_values="$nats_chart_dir/trust-values.yaml"
init_args=()
kubectl get secret kubemoot-nats-trust -n kubemoot >/dev/null 2>&1 && init_args=(--existing)
bus_init_output="$("$HERE/bus-init.sh" "${init_args[@]}")"
# The Secret is applied from the pipe, so no seed is written to a file; only the public values are.
printf '%s\n' "$bus_init_output" | python3 -c '
import sys
secret, _, values = sys.stdin.read().partition("# ---- nats-values ----")
open(sys.argv[1], "w").write(values)
sys.stdout.write(secret)
' "$trust_values" | { if [ "${#init_args[@]}" -eq 0 ]; then kubectl apply -f - >/dev/null; else cat >/dev/null; fi; }
nats_chart="$("$HERE/fetch-chart.sh" nats https://nats-io.github.io/k8s/helm/charts/ nats "$nats_chart_dir")"
helm upgrade --install nats "$nats_chart" --namespace nats --create-namespace \
  --values "$HERE/nats-values.yaml" --values "$trust_values" --wait --timeout 10m
qs_mark_namespaces
qs_mark_release nats nats

step "2/6 Ollama on CPU, and the CloudNativePG operator for the vector store"
kubectl apply -f "$HERE/ollama.yaml"
# The vector store is a PostgreSQL with pgvector that the Kubemoot chart runs as a CloudNativePG
# Cluster (operator-values.yaml); CloudNativePG is a prerequisite, like NATS. Its pgvector image is
# mounted as an image volume, which needs Kubernetes 1.35 or later.
helm upgrade --install cnpg cloudnative-pg --repo https://cloudnative-pg.github.io/charts --version "$CNPG_CHART_VERSION" \
  --namespace cnpg-system --create-namespace --wait --timeout 10m
kubectl rollout status deployment/ollama -n ollama --timeout="${READY_TIMEOUT}s"
qs_mark_namespaces
qs_mark_release cnpg cnpg-system

step "3/6 Kubemoot operator ($KUBEMOOT_CHART), its ModelServer and catalog model"
# A checkout carries the dashboard as a local subchart that must be built into charts/.
[ -d "$KUBEMOOT_CHART" ] && helm dependency build "$KUBEMOOT_CHART" >/dev/null
chart_args=(--namespace kubemoot --create-namespace --values "$HERE/operator-values.yaml" --wait --timeout 10m)
[ -n "$KUBEMOOT_CHART_VERSION" ] && chart_args+=(--version "$KUBEMOOT_CHART_VERSION")
# The catalog model is the first models entry of the ModelServer in operator-values.yaml.
[ -n "$QUICKSTART_MODEL" ] && chart_args+=(--set-string "modelServers[0].models[0].model=$QUICKSTART_MODEL")
if [ -n "$KUBEMOOT_IMAGE_TAG" ]; then
  # Locally built images, already loaded into the cluster under the chart's default
  # registry prefix. Component images are "name:tag"; the chart adds the registry.
  # The dashboard image is not built locally, so it stays off in this mode.
  chart_args+=(--set "dashboard.enabled=false"
               --set "image.tag=$KUBEMOOT_IMAGE_TAG"
               --set "image.pullPolicy=IfNotPresent"
               --set "placementService.image=placement-service:$KUBEMOOT_IMAGE_TAG"
               --set "kubemootConfig.images.agentRuntime=agent-runtime:$KUBEMOOT_IMAGE_TAG"
               --set "kubemootConfig.images.discussionGateway=discussion-gateway:$KUBEMOOT_IMAGE_TAG")
fi
# Helm installs CRDs on first install and never upgrades them, so apply the chart's CRDs
# explicitly: a rerun on an existing cluster then picks up new fields too.
crd_args=("$KUBEMOOT_CHART"); [ -n "$KUBEMOOT_CHART_VERSION" ] && crd_args+=(--version "$KUBEMOOT_CHART_VERSION")
helm show crds "${crd_args[@]}" | kubectl apply --server-side --force-conflicts -f -
helm upgrade --install kubemoot-operator "$KUBEMOOT_CHART" "${chart_args[@]}"
qs_mark_release kubemoot-operator kubemoot

step "4/6 The vector store, ModelServer ollama-local and its catalog model"
wait_for "the vector store (CloudNativePG Cluster kubemoot-vectors)" "$READY_TIMEOUT" \
  bash -c "[ \"\$(kubectl get cluster kubemoot-vectors -n kubemoot -o jsonpath='{.status.conditions[?(@.type==\"Ready\")].status}')\" = True ] && echo true"
wait_for "ModelServer ollama-local" "$READY_TIMEOUT" \
  kubectl get modelserver ollama-local -n kubemoot -o jsonpath='{.status.ready}'
# The operator downloads the model onto the server; the Model is ready once it is there.
wait_for "catalog model" "$READY_TIMEOUT" \
  kubectl get models -n kubemoot -o jsonpath='{.items[?(@.spec.serverRef=="ollama-local")].status.ready}'

step "5/6 The hello Moot, which owns namespace $CREW_NS, and its crew"
# The Moot is cluster scoped and makes its own namespace (pattern *: the namespace is the Moot's name).
kubectl apply -f "$HERE/crew/moot.yaml"
qs_mark moot "$CREW_NS"
wait_for "namespace $CREW_NS of Moot $CREW_NS" "$READY_TIMEOUT" \
  bash -c "[ \"\$(kubectl get moot $CREW_NS -o jsonpath='{.status.namespace}')\" = $CREW_NS ] && echo true"
qs_mark_namespaces
# The crew ships no Models; its agents are scheduled from the catalog.
kubectl apply -n "$CREW_NS" -f "$HERE/crew/promptmodules.yaml" -f "$HERE/crew/agents.yaml" -f "$HERE/crew/crew.yaml"
qs_mark crew "$CREW" -n "$CREW_NS"
wait_for "Crew $CREW" "$READY_TIMEOUT" \
  kubectl get crew "$CREW" -n "$CREW_NS" -o jsonpath='{.status.ready}'
kubectl rollout status deployment -n "$CREW_NS" -l kubemoot.ai/crew="$CREW" --timeout="${READY_TIMEOUT}s"

step "6/6 Ask: $QUESTION"
# The namespace's door (the Moot's one gateway) is reached through the API server's service proxy, so
# the only credential needed is the kubeconfig already in use (kmctl does the same).
proxy="/api/v1/namespaces/$CREW_NS/services/moot-door:80/proxy/api/v1/discussions/$CREW"
body="$(python3 -c 'import json,sys; print(json.dumps({"message": sys.argv[1]}))' "$QUESTION")"
conversation="$(printf '%s' "$body" | kubectl create --raw "$proxy" -f - \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["conversationId"])')"
echo "conversation $conversation started; streaming until synthesis"
# The stream is server-sent events, one JSON object per "data:" line with the event
# kind in its "type" field; it closes on "done", so kubectl returns it whole. Capture it
# first so a transport failure is reported as such, not as a missing synthesis.
stream="$QS_TMP/stream"
if ! timeout "$ASK_TIMEOUT" kubectl get --raw "$proxy/$conversation/stream" > "$stream"; then
  echo "quickstart: could not read the discussion stream (gateway unreachable or ASK_TIMEOUT hit)" >&2; exit 1
fi
answer="$(python3 -c '
import json, sys
answer = ""
for line in sys.stdin:
    if not line.startswith("data:"):
        continue
    event = json.loads(line[5:])
    kind = event.get("type")
    if kind == "synthesis":
        answer = event.get("content", "")
    elif kind == "error":
        sys.exit("discussion error: " + event.get("error", line.strip()))
    elif kind == "phase":
        print("  " + event.get("agent", "") + " " + event.get("status", "") + " " + event.get("signal", ""), file=sys.stderr)
print(answer)
' < "$stream")"

printf '\n--- answer ---\n%s\n--------------\n' "$answer"
[ -n "$answer" ] || { echo "quickstart: no synthesis received" >&2; exit 1; }
case "$answer" in
  "The discussion could not be started"*) echo "quickstart: gateway could not start the discussion" >&2; exit 1 ;;
esac
if [ -n "$EXPECT" ] && ! printf '%s' "$answer" | grep -qi -- "$EXPECT"; then
  echo "quickstart: answer does not mention '$EXPECT'" >&2; exit 1
fi
# The answer must have been placed: every model call names the server the scheduler chose and why.
echo "placement of each model call:"
"$HERE/check-placement.sh" "$stream"
echo "quickstart: PASS"
echo "dashboard (no login, so it is not exposed): kubectl port-forward -n kubemoot svc/kubemoot-operator-dashboard 8080:80"
echo "then open http://localhost:8080/dashboard"
