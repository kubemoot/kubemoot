#!/bin/bash
# Smoke Test - quick validation of a deploy
# Tests core functionality without full CRD coverage. Two tiers (SMOKE_TIER):
#   short   (default) the operator is up and leading, the CRDs are installed, the ModelServers are
#           Ready and answer their models list, the KubemootConfig is present: seconds, and no
#           model call, so a deploy does not occupy an accelerator
#   medium  also asks a crew real questions by the bus and by the queue and waits for answers
#           (minutes on the accelerators): the Staging workflow and on demand

set -e

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "${SCRIPT_DIR}/lib.sh"
source "${SCRIPT_DIR}/lib-ask.sh"
source "${SCRIPT_DIR}/lib-modelserver.sh"

SMOKE_TIER="${SMOKE_TIER:-short}"
NAMESPACE="${NAMESPACE:-kubemoot}"
TEST_NAME="Smoke Test"

echo ""
echo "=============================================="
echo "  Operator - Smoke Test"
echo "=============================================="
echo ""
echo "  Namespace: $NAMESPACE"
echo ""

# The time gates below are written for the reference platform; the cluster's scale multiplies them.
resolve_time_scale

# Pre-flight checks
log_section "Pre-flight Checks"

if ! kubectl cluster-info &>/dev/null; then
    log_fail "Cannot connect to Kubernetes cluster"
    exit 1
fi
log_ok "Kubernetes cluster accessible"

if ! kubectl get namespace "$NAMESPACE" &>/dev/null; then
    log_fail "Namespace '$NAMESPACE' does not exist"
    exit 1
fi
log_ok "Namespace '$NAMESPACE' exists"

if [ -z "$(kubectl get deployment -n "$NAMESPACE" -l "$OPERATOR_SELECTOR" -o name 2>/dev/null)" ]; then
    log_fail "Operator not deployed"
    exit 1
fi
log_ok "Operator is deployed"

# Check operator is running
OPERATOR_READY=$(kubectl get deployment -n "$NAMESPACE" -l "$OPERATOR_SELECTOR" -o jsonpath='{.items[0].status.readyReplicas}' 2>/dev/null || echo "0")
if [[ "$OPERATOR_READY" -lt 1 ]]; then
    log_fail "Operator not ready"
    exit 1
fi
log_ok "Operator is ready"

# A Ready pod is not yet a running operator: wait until a Ready pod holds the leader lease
wait_for_operator_leader || exit 1

# Test 1: ModelServer
log_section "Test 1: ModelServer Check"

# Any Ready ModelServer, vLLM or Ollama: Ready as the operator published it, and it answers
# its models list. The check changes nothing in the cluster.
modelserver_smoke_check

# Test 2: KubemootConfig exists
log_section "Test 2: KubemootConfig Check"

if kubectl get kubemootconfig default &>/dev/null; then
    log_ok "KubemootConfig 'default' exists"

    # Check images are set
    INDEXER=$(kubectl get kubemootconfig default -o jsonpath='{.spec.images.indexer}' 2>/dev/null)
    if [[ -n "$INDEXER" && "$INDEXER" != *":latest"* ]]; then
        log_ok "KubemootConfig has versioned indexer image: $INDEXER"
    else
        log_fail "KubemootConfig indexer image missing or uses :latest"
    fi
else
    log_fail "KubemootConfig 'default' not found"
fi

# Test 3: CRDs installed
log_section "Test 3: CRD Installation Check"

EXPECTED_CRDS="modelservers models embeddingmodels mcpservers mcpgateways ragsources agents mcpqualitypolicies mcpcatalogs mcpserverreports kubemootconfigs"
for crd in $EXPECTED_CRDS; do
    if kubectl get crd "${crd}.kubemoot.ai" &>/dev/null; then
        log_ok "CRD '${crd}.kubemoot.ai' installed"
    else
        log_fail "CRD '${crd}.kubemoot.ai' missing"
    fi
done

# Test 4: a crew answers a question
log_section "Test 4: Crew Answers a Question"

if [ "$SMOKE_TIER" != medium ]; then
    log_skip "Crew answer check is a medium test (SMOKE_TIER=medium); it runs in the Staging workflow and on demand"
else

# A Ready crew that never answers must fail here, so the check asks a real question over
# the bus (the dashboard's path) and through the request queue (the API's path) and waits
# for the coordinator's synthesis. The wait ends on that message; ASK_TIMEOUT is only the
# safety net. It is the reference value of the time gate, in seconds: the cluster's time scale
# multiplies it, once per question. The Integration Test workflow sizes its wait from the same
# SMOKE_ASK_REFERENCE, so the Job does not set ASK_TIMEOUT.
ASK_TIMEOUT="${ASK_TIMEOUT:-$SMOKE_ASK_REFERENCE}"
NATS_URL="${NATS_URL:-nats://nats.nats.svc.cluster.local:4222}"
# Ask a crew that holds discussions (declared state: see first_discussion_crew), or the one
# SMOKE_CREW=<namespace>/<crew> names.
CREWS_JSON=$(mktemp)
AGENTS_JSON=$(mktemp)
kubectl get crews -A -o json >"$CREWS_JSON" 2>/dev/null || true
kubectl get agents -A -o json >"$AGENTS_JSON" 2>/dev/null || true
CREW_TARGET=$(pick_crew "$CREWS_JSON" "$AGENTS_JSON")
rm -f "$CREWS_JSON" "$AGENTS_JSON"
if [ -z "$CREW_TARGET" ]; then
    log_skip "Crew answer check: no Ready crew holds discussions on the general channel (set SMOKE_CREW=<namespace>/<crew> to choose one), skipped"
elif ! command -v nats &>/dev/null; then
    log_fail "Crew answer check: the nats CLI is not installed, so the crew cannot be asked"
else
    read -r CREW_NS CREW_NAME <<<"$CREW_TARGET"
    log_info "Asking crew $CREW_NS/$CREW_NAME over $NATS_URL"
    ask_wait=""
    NATS_CREDS=$(mktemp)
    export NATS_CREDS  # the nats CLI reads its credential from here
    trap 'revoke_bus_access "$SMOKE_BUS_ACCESS"; rm -f "$NATS_CREDS"' EXIT
    if ! grant_bus_access "$SMOKE_BUS_ACCESS" "$CREW_NS" "$NATS_CREDS"; then
        log_fail "Crew $CREW_NS/$CREW_NAME: the operator did not issue a bus credential for namespace $CREW_NS (BusAccess $SMOKE_BUS_ACCESS)"
    else
        for how in bus queue; do
            scale_wait "$ASK_TIMEOUT" ask_wait
            if result=$(ask_crew "$how" "$CREW_NS" "$CREW_NAME" "$NATS_URL" "$ask_wait"); then
                log_ok "Crew $CREW_NS/$CREW_NAME answered a question by the $how: $result"
            else
                log_fail "Crew $CREW_NS/$CREW_NAME did not answer a question by the $how: $result"
            fi
        done
    fi
fi

fi

# Results
exit_with_results
