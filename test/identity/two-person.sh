#!/usr/bin/env bash
# The two-person identity test, on kind.
#
# It builds the operator and the discussion gateway from this checkout, installs them with
# NATS and the reference Dex, applies a Moot whose door verifies Dex's ID tokens
# (spec.door.access.oidc) with three crews behind it, signs alice and bob in by the password grant,
# and asserts who the door lets in and what each person can see of the other's conversation, also
# across two crews of the one Moot. It also applies a namespace with a crew and no Moot, where the
# operator makes the default Moot, whose door must refuse a caller with no verified identity, and a
# declared Moot with allowAnonymous, which accepts one and makes its own namespace (a Moot is cluster
# scoped and owns the namespace its pattern names).
#
# The crews have no agents and no model: every assertion is decided at the door and in the bus
# record the door writes, before any agent could answer. Nothing real is called and the run
# needs no accelerator.
#
# Usage: two-person.sh
# Environment:
#   KEEP_CLUSTER=1   leave the kind cluster (and its kubeconfig path in the output) after the run
#   IDENTITY_KIND_CLUSTER=name   use this existing kind cluster (and the kubeconfig in KUBECONFIG)
#                    instead of making and deleting one
# The kubeconfig is a throwaway file: the default kubeconfig is never read or changed.
# Needs: kind (or a cluster), kubectl, helm, docker, go, curl, jq, openssl, htpasswd or python3 bcrypt.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
# shellcheck source=lib.sh
source "$HERE/lib.sh"
# shellcheck source=../lib-nats.sh
source "$HERE/../lib-nats.sh"

NS=identity-test
CREW=door-test
CLUSTER="${IDENTITY_KIND_CLUSTER:-kubemoot-identity-$$}"
OWN_CLUSTER=true
[ -z "${IDENTITY_KIND_CLUSTER:-}" ] || OWN_CLUSTER=false
TTL=20s
# nats-box, by digest: the client the test reads the bus with.
NATS_BOX="natsio/nats-box:0.20.2@sha256:5162fca0f56ebe6f78e612e1ded143ce978e088393476033020e6251358dba6f"
IMAGE_TAG=ci

for t in kubectl helm docker go curl jq openssl; do identity_need "$t"; done
work="$(mktemp -d)"
failures=0
forward_pids=()

cleanup() {
  local rc=$?
  for pid in ${forward_pids[@]+"${forward_pids[@]}"}; do kill "$pid" 2>/dev/null || true; done
  if $OWN_CLUSTER; then
    if [ -n "${KEEP_CLUSTER:-}" ]; then
      echo "cluster kept: KUBECONFIG=$work/kubeconfig (kind delete cluster --name $CLUSTER)"
      exit "$rc"
    fi
    kind delete cluster --name "$CLUSTER" >/dev/null 2>&1 || true
  fi
  rm -rf "$work"
  exit "$rc"
}
trap cleanup EXIT

step() { printf '\n== %s ==\n' "$*"; }

# pass/fail NAME [MESSAGE]: one line per assertion, the failure says what was expected.
pass() { echo "ok   $1"; }
fail() { echo "FAIL $1: $2"; failures=$((failures + 1)); }

# busaccess_active NAME: the access has a credential (the command is evaluated on every poll).
busaccess_active() { [ "$(kubectl get busaccess "$1" -o jsonpath='{.status.phase}')" = Active ]; }

# wait_until LABEL SECONDS COMMAND...: poll until COMMAND succeeds. The budget is a safety net.
wait_until() {
  local label="$1" budget="$2"; shift 2
  local deadline=$(( $(date +%s) + budget ))
  until "$@" >/dev/null 2>&1; do
    [ "$(date +%s)" -lt "$deadline" ] || { echo "two-person: $label not ready after ${budget}s" >&2; return 1; }
    sleep 3
  done
}

# forward NAMESPACE SERVICE LOCALPORT REMOTEPORT: a port-forward that stays up for the run.
forward() {
  kubectl -n "$1" port-forward "svc/$2" "$3:$4" >/dev/null 2>&1 &
  forward_pids+=("$!")
}

# --- the cluster ---------------------------------------------------------------------------
step "cluster"
identity_need kind
if $OWN_CLUSTER; then
  export KUBECONFIG="$work/kubeconfig"
  kind create cluster --name "$CLUSTER" --kubeconfig "$KUBECONFIG" --wait 180s >/dev/null
fi
kubectl get nodes -o name

# --- images from this checkout -------------------------------------------------------------
step "images built from this checkout"
mkdir -p "$work/image"
cp /etc/ssl/certs/ca-certificates.crt "$work/image/ca-certificates.crt"
printf 'FROM scratch\nCOPY ca-certificates.crt /etc/ssl/certs/ca-certificates.crt\nCOPY app /app\nUSER 65532:65532\nENTRYPOINT ["/app"]\n' >"$work/image/Dockerfile"
build_image() { # NAME MODULE PACKAGE
  (cd "$ROOT/$2" && "$ROOT/.github/scripts/go-build-static.sh" "$work/image/app" "$3")
  docker build -q -t "ghcr.io/kubemoot/$1:$IMAGE_TAG" "$work/image" >/dev/null
  kind load docker-image --name "$CLUSTER" "ghcr.io/kubemoot/$1:$IMAGE_TAG" >/dev/null
}
build_image kubemoot-operator operator ./cmd/
cp "$work/image/app" "$work/operator-app"
build_image discussion-gateway discussion-gateway .

# --- NATS, the operator, Dex ---------------------------------------------------------------
step "NATS and the operator"
install_nats_operator_mode "$ROOT" "$work/operator-app" "$work"
chart="$ROOT/operator/chart/kubemoot-operator"
helm dependency build "$chart" >/dev/null
kubectl apply --server-side --force-conflicts -f "$chart/crds" >/dev/null
helm upgrade --install kubemoot-operator "$chart" --namespace kubemoot --create-namespace \
  --values "$HERE/operator-values.yaml" \
  --set "nats.bus.defaultStorageCap=2GiB" \
  --set "image.tag=$IMAGE_TAG" --set "image.pullPolicy=IfNotPresent" \
  --set "kubemootConfig.images.discussionGateway=discussion-gateway:$IMAGE_TAG" >/dev/null
# Not helm --wait: it would also wait for the placement service, whose image this test does not
# load and whose NATS credentials the operator makes only once a crew exists. The test needs the operator.
kubectl -n kubemoot rollout status deploy/kubemoot-operator --timeout=300s

step "Dex"
state="${IDENTITY_STATE_DIR:-$work/identity}"
IDENTITY_STATE_DIR="$state" ID_TOKEN_TTL="$TTL" "$HERE/install-dex.sh" >/dev/null
echo "Dex is up at $DEX_ISSUER"

# --- the crew --------------------------------------------------------------------------------
step "the crew"
ca_bundle="$(sed 's/^/          /' "$state/ca.crt")"
sed -e "s|@NAMESPACE@|$NS|g" -e "s|@CREW@|$CREW|g" -e "s|@ISSUER@|$DEX_ISSUER|g" \
  -e "s|@AUDIENCE@|$DOOR_CLIENT|g" -e "s|@HASH_KEY@|$(random_secret)|g" \
  "$HERE/crew.yaml.tmpl" | awk -v bundle="$ca_bundle" '{ if ($0 == "@CA_BUNDLE@") print bundle; else print }' \
  | kubectl apply -f - >/dev/null
wait_until "the Moot's door" 300 \
  kubectl -n "$NS" wait --for=condition=Available "deployment/moot-door" --timeout=10s
kubectl get moot "$NS" -o jsonpath='{range .status.conditions[?(@.type=="Authentication")]}Authentication={.status} reason={.reason}{"\n"}{end}'
# The Moot's store is the other Deployment of the namespace; the gateways are the rest.
gateways="$(kubectl -n "$NS" get deploy -o name | grep -v '/moot-store$' || true)"
if [ "$(printf '%s' "$gateways" | grep -c .)" -ne 1 ]; then
  fail "one gateway serves the namespace" "deployments: $(tr '\n' ' ' <<<"$gateways")"
else pass "one gateway serves the namespace's three crews"; fi

# --- reaching the door and Dex ---------------------------------------------------------------
GW_PORT=18443
DEX_PORT=15556
GW_HOST="moot-door.${NS}.svc"
forward "$NS" moot-door "$GW_PORT" 443
forward "$DEX_NAMESPACE" dex "$DEX_PORT" 5556
kubectl -n kubemoot get configmap kubemoot-ca -o jsonpath='{.data.ca\.crt}' >"$work/install-ca.crt"
wait_until "the port-forward to the door" 60 curl -s --cacert "$work/install-ca.crt" \
  --resolve "$GW_HOST:$GW_PORT:127.0.0.1" "https://$GW_HOST:$GW_PORT/health"
wait_until "the port-forward to Dex" 60 curl -s --cacert "$state/ca.crt" \
  --resolve "dex.${DEX_NAMESPACE}.svc:$DEX_PORT:127.0.0.1" "https://dex.${DEX_NAMESPACE}.svc:$DEX_PORT/dex/healthz"

# A token for alice or bob, fresh: tokens live $TTL, so each phase asks for its own.
# kmctl and kmctl-plain are tokens from kmctl's own public client (no secret): kmctl asks the
# issuer for the door's audience with the cross-client scope, so its token names the door.
token_of() { # alice|bob [door|other|kmctl|kmctl-plain]
  local client="$DOOR_CLIENT" secret="$state/door-client.secret" scope=()
  case "${2:-door}" in
    other) client="$OTHER_CLIENT" secret="$state/other-client.secret" ;;
    kmctl) client="$KMCTL_CLIENT" secret=/dev/null scope=("$(kmctl_scope)") ;;
    kmctl-plain) client="$KMCTL_CLIENT" secret=/dev/null scope=("openid profile email groups offline_access") ;;
    pilot) client="$PILOT_CLIENT" secret="$state/pilot-client.secret" scope=("$(kmctl_scope)") ;;
    pilot-plain) client="$PILOT_CLIENT" secret="$state/pilot-client.secret" scope=("openid profile email groups offline_access") ;;
  esac
  password_grant "$DEX_PORT" "$state/ca.crt" "$client" "$(cat "$secret")" "$1@example.org" "$(cat "$state/$1.password")" ${scope[@]+"${scope[@]}"}
}

# api TOKEN METHOD PATH [BODY]: the HTTP status of one call to the door; the body is in $work/body.
# A call that streams is cut after 3 seconds and still reports the status it began with.
api() {
  local tok="$1" method="$2" path="$3" body="${4:-}" code
  local args=(-sS -m 3 -o "$work/body" -w '%{http_code}' --cacert "$work/install-ca.crt"
    --resolve "$GW_HOST:$GW_PORT:127.0.0.1" -X "$method")
  [ -z "$tok" ] || args+=(-H "Authorization: Bearer $tok")
  [ -z "$body" ] || args+=(-H 'Content-Type: application/json' -d "$body")
  code="$(curl "${args[@]}" "https://$GW_HOST:$GW_PORT$path" 2>/dev/null)" || true
  printf '%s' "${code:-000}"
}

# expect NAME WANT ACTUAL [DETAIL]
expect() {
  if [ "$3" = "$2" ]; then pass "$1"; else fail "$1" "want HTTP $2, got HTTP $3 ${4:+($4)}"; fi
}

base="/api/v1/discussions/$CREW"
ask='{"message":"Who asked this?"}'

step "(a) no token"
expect "(a) a question with no token is refused" 401 "$(api "" POST "$base" "$ask")" "the crew has allowAnonymous false"
expect "(a) listing with no token is refused" 401 "$(api "" GET "$base")"

step "(b) tokens the door must refuse"
openssl genrsa -out "$work/forger.pem" 2048 >/dev/null 2>&1
far="$(( $(date +%s) + 3600 ))"
other_issuer="$(forge_jwt "$work/forger.pem" https://evil.example/dex "$DOOR_CLIENT" alice "$far")"
expect "(b) a token from another issuer is refused" 401 "$(api "$other_issuer" POST "$base" "$ask")"
forged="$(forge_jwt "$work/forger.pem" "$DEX_ISSUER" "$DOOR_CLIENT" alice "$far")"
expect "(b) a token with Dex's name and another key is refused" 401 "$(api "$forged" POST "$base" "$ask")"
expect "(b) a token for another client of the same Dex (wrong audience) is refused" 401 \
  "$(api "$(token_of alice other)" POST "$base" "$ask")"
expect "(b) text that is not a token is refused" 401 "$(api "not-a-token" POST "$base" "$ask")"
short_lived="$(token_of alice)"
expect "(b) the same token is accepted while it lives" 200 "$(api "$short_lived" GET "$base")" "control for the expiry case"
# The token carries its own expiry; wait for the clock to pass it, as the door does.
exp="$(jwt_claims "$short_lived" | jq -r .exp)"
until [ "$(date +%s)" -gt "$exp" ]; do sleep 1; done
expect "(b) an expired token is refused" 401 "$(api "$short_lived" GET "$base")"

step "(d) alice asks and sees her conversation"
alice_tok="$(token_of alice)"
code="$(api "$alice_tok" POST "$base" "$ask")"
expect "(d) alice's question is accepted" 200 "$code" "$(cat "$work/body")"
conv="$(jq -r '.conversationId // empty' "$work/body")"
[ -n "$conv" ] || { fail "(d) alice's question answered with a conversation id" "none in: $(cat "$work/body")"; conv=missing; }
echo "alice's conversation: $conv"

# The crew has no agents, so nothing answers. A conversation is listed once its thread_start is
# on the bus; this stands in for the coordinator, copying the principal of the queued request
# onto it, as the coordinator does.
kubectl -n nats delete pod natsbox --ignore-not-found --wait=true >/dev/null
kubectl -n nats run natsbox --image="$NATS_BOX" --restart=Never --command -- sleep 3600 >/dev/null
wait_until "nats-box" 120 kubectl -n nats wait --for=condition=Ready pod/natsbox --timeout=10s
# The bus is in operator mode: every connection needs a credential. A write break-glass access to the
# test's namespace (BusAccess) gives the one the test reads the bus and stands in for the coordinator with.
kubectl apply -f - >/dev/null <<YAML
apiVersion: kubemoot.ai/v1alpha1
kind: BusAccess
metadata: {name: identity-test}
spec: {namespace: $NS, reason: "the identity test reads the request stream and stands in for the coordinator", duration: 60m, write: true}
YAML
wait_until "BusAccess identity-test" 120 busaccess_active identity-test
kubectl -n kubemoot get secret busaccess-identity-test -o jsonpath='{.data.nats\.creds}' | base64 -d \
  | kubectl -n nats exec -i natsbox -- sh -c 'cat > /tmp/bus.creds'
nats_cli() { kubectl -n nats exec natsbox -- nats --server nats://nats.nats.svc:4222 --creds /tmp/bus.creds "$@"; }
request_subject="kubemoot.request.${NS}.${CREW}.q"
queued="$(nats_cli stream get "KUBEMOOT_REQUEST_${CREW}" --last-for "$request_subject" --json | jq -r '.data' | base64 -d)"
echo "queued request: $(jq -c 'del(.message)' <<<"$queued")"

# (e) the bus principal of alice's turn names alice: the keyed hash of her subject, issued by oidc.
hash_key="$(kubectl -n "$NS" get secret door-hash-key -o jsonpath='{.data.hash-key}' | base64 -d)"
principal_id() { # SUBJECT: the id the door gives a person: HMAC-SHA256 of "oidc", a zero byte, the issuer URL, a zero byte and the subject, 32 hex digits
  { printf 'oidc\0%s\0' "$DEX_ISSUER"; printf '%s' "$1"; } | openssl dgst -sha256 -hmac "$hash_key" -binary | od -An -tx1 | tr -d ' \n' | head -c 32
}
alice_sub="$(jwt_claims "$alice_tok" | jq -r .sub)"
want_id="$(principal_id "$alice_sub")"
got="$(jq -r '[.principal.kind, .principal.issuer, .principal.id] | join(" ")' <<<"$queued")"
if [ "$got" = "subscriber oidc $want_id" ]; then pass "(e) the bus principal of alice's question names alice"; else
  fail "(e) the bus principal of alice's question names alice" "want 'subscriber oidc $want_id', got '$got'"; fi
if grep -q "$alice_sub" <<<"$queued"; then fail "(e) the bus holds no raw subject" "the queued request holds alice's subject"; else
  pass "(e) the bus holds a hashed id, not alice's subject"; fi
if grep -q "$alice_tok" <<<"$queued"; then fail "(e) the bus holds no token" "the queued request holds alice's token"; else
  pass "(e) the bus holds no token"; fi

thread="thread-$(cat /proc/sys/kernel/random/uuid)"
start="$(jq -cn --arg conv "$conv" --arg thread "$thread" --argjson principal "$(jq -c .principal <<<"$queued")" '{
  messageId: ("m-" + $thread), threadId: $thread, agentName: "stand-in-coordinator", messageType: "thread_start",
  content: "Who asked this?", channel: "broadcast", metadata: {conversationId: $conv, userQuery: "Who asked this?"},
  principal: $principal}')"
nats_cli pub "kubemoot.discuss.${NS}.${CREW}.broadcast.${thread}" "$start" >/dev/null

alice_tok="$(token_of alice)"
listed() { # TOKEN: the conversation ids the door lists for this caller
  api "$1" GET "$base" >/dev/null; jq -r '.conversations[]?.conversationId' "$work/body"
}
alice_lists_it() { grep -qx "$conv" <<<"$(listed "$alice_tok")"; }
wait_until "alice's conversation in her list" 60 alice_lists_it
if grep -qx "$conv" <<<"$(listed "$alice_tok")"; then pass "(d) alice's conversation is in her list"; else
  fail "(d) alice's conversation is in her list" "not listed: $(cat "$work/body")"; fi
expect "(d) alice reads her conversation's state" 200 "$(api "$alice_tok" GET "$base/$conv/state")" "$(head -c 200 "$work/body")"
expect "(d) alice may follow her conversation's stream" 200 "$(api "$alice_tok" GET "$base/$conv/stream")"

step "(c) bob cannot see, follow or control it"
bob_tok="$(token_of bob)"
if grep -qx "$conv" <<<"$(listed "$bob_tok")"; then fail "(c) alice's conversation is not listed for bob" "bob's list holds it"; else
  pass "(c) alice's conversation is not listed for bob"; fi
expect "(c) bob cannot read its state" 404 "$(api "$bob_tok" GET "$base/$conv/state")"
expect "(c) bob cannot watch its stream" 404 "$(api "$bob_tok" GET "$base/$conv/stream")"
expect "(c) bob cannot pause it" 404 "$(api "$bob_tok" POST "$base/$conv/pause")"
expect "(c) bob cannot resume it" 404 "$(api "$bob_tok" POST "$base/$conv/resume")"
expect "(c) bob cannot stop it" 404 "$(api "$bob_tok" POST "$base/$conv/stop")"
expect "(c) bob cannot delete it" 404 "$(api "$bob_tok" DELETE "$base/$conv")"
# This crew keeps no person's token, so a renewal is refused for everyone (403) before ownership is
# asked; what matters is that bob is never let through.
renew="$(api "$bob_tok" PUT "$base/$conv/credential" '{}')"
case "$renew" in
  403 | 404) pass "(c) bob cannot renew a credential on it (HTTP $renew)" ;;
  *) fail "(c) bob cannot renew a credential on it" "want HTTP 403 or 404, got HTTP $renew" ;;
esac
expect "(c) bob asking into alice's conversation is refused" 404 \
  "$(api "$bob_tok" POST "$base" "$(jq -cn --arg c "$conv" '{message: "mine now", conversationId: $c}')")"
expect "(c) bob may still ask his own question" 200 "$(api "$bob_tok" POST "$base" '{"message":"Who am I?"}')"
bob_queued="$(nats_cli stream get "KUBEMOOT_REQUEST_${CREW}" --last-for "$request_subject" --json | jq -r '.data' | base64 -d)"
bob_sub="$(jwt_claims "$bob_tok" | jq -r .sub)"
if [ "$(jq -r .principal.id <<<"$bob_queued")" = "$(principal_id "$bob_sub")" ] && [ "$(principal_id "$bob_sub")" != "$want_id" ]; then
  pass "(e) bob's question names bob, not alice"; else fail "(e) bob's question names bob, not alice" "principal: $(jq -c .principal <<<"$bob_queued")"; fi
expect "(d) alice still reads her conversation after bob's attempts" 200 "$(api "$(token_of alice)" GET "$base/$conv/state")"

# --- (g) a person signed in through kmctl ------------------------------------------------------
# kmctl signs a person in as its own public client (kmctl's flow is authorization code with PKCE,
# which needs a browser, so this test gets the same token by the password grant on the same
# client with the same scopes: what the door sees is identical, an ID token issued to the kmctl
# client that names the door as its audience). The unit tests of kmctl cover the browser flow.
step "(g) a token as kmctl gets one"
kmctl_tok="$(token_of alice kmctl)"
claims="$(jwt_claims "$kmctl_tok")"
if jq -e --arg door "$DOOR_CLIENT" '[.aud] | flatten | index($door) != null' <<<"$claims" >/dev/null && [ "$(jq -r .azp <<<"$claims")" = "$KMCTL_CLIENT" ]; then
  pass "(g) the token was issued to kmctl's client (azp) and names the door in its audience"
else fail "(g) the token names the door and was issued to kmctl (azp)" "claims: $(jq -c '{aud, azp}' <<<"$claims")"; fi
expect "(g) the door accepts alice's token from kmctl's client" 200 "$(api "$kmctl_tok" GET "$base")" "$(head -c 200 "$work/body")"
expect "(g) alice asks with it" 200 "$(api "$kmctl_tok" POST "$base" '{"message":"Asked through kmctl."}')"
kmctl_conv="$(jq -r '.conversationId // empty' "$work/body")"
via_kmctl="$(nats_cli stream get "KUBEMOOT_REQUEST_${CREW}" --last-for "$request_subject" --json | jq -r '.data' | base64 -d)"
if [ "$(jq -r .principal.id <<<"$via_kmctl")" = "$want_id" ]; then pass "(g) the same person through kmctl is the same principal as through the door's client"; else
  fail "(g) the same person through kmctl is the same principal" "want $want_id, got $(jq -r .principal.id <<<"$via_kmctl")"; fi
# The stand-in coordinator never saw this turn, so the conversation has no state yet; what the door
# decides is that it is alice's: bob is told it does not exist, and the id is not alice's earlier one.
[ -n "$kmctl_conv" ] || fail "(g) alice's question with kmctl's token answered with a conversation id" "none in: $(cat "$work/body")"
if [ -n "$kmctl_conv" ] && [ "$kmctl_conv" != "$conv" ]; then pass "(g) the question became a conversation of its own"; else
  fail "(g) the question became a conversation of its own" "got '$kmctl_conv'"; fi
plain_tok="$(token_of alice kmctl-plain)"
if jq -e --arg door "$DOOR_CLIENT" '[.aud] | flatten | index($door) == null' <<<"$(jwt_claims "$plain_tok")" >/dev/null; then
  pass "(g) a token from kmctl's client without the cross-client scope does not name the door"; else
  fail "(g) a token without the cross-client scope does not name the door" "claims: $(jwt_claims "$plain_tok" | jq -c '{aud, azp}')"; fi
expect "(g) that token is refused, so the cross-client trust is what lets kmctl in" 401 "$(api "$plain_tok" GET "$base")"

# --- (h) a person signed in through the Homelab Pilot web server -------------------------------
# The web server signs a person in as its own confidential client (authorization code with PKCE and
# the client secret, which needs a browser), so this test gets the same token by the password grant
# on the same client with the same scopes: an ID token issued to the web server's client that names
# the door as its audience. The web server's own unit tests cover the browser flow against a fake issuer.
step "(h) a token as the Homelab Pilot web server gets one"
pilot_tok="$(token_of alice pilot)"
claims="$(jwt_claims "$pilot_tok")"
if jq -e --arg door "$DOOR_CLIENT" '[.aud] | flatten | index($door) != null' <<<"$claims" >/dev/null && [ "$(jq -r .azp <<<"$claims")" = "$PILOT_CLIENT" ]; then
  pass "(h) the token was issued to the web server's client (azp) and names the door in its audience"
else fail "(h) the token names the door and was issued to the web server (azp)" "claims: $(jq -c '{aud, azp}' <<<"$claims")"; fi
expect "(h) the door accepts alice's token from the web server's client" 200 "$(api "$pilot_tok" GET "$base")" "$(head -c 200 "$work/body")"
expect "(h) alice asks with it" 200 "$(api "$pilot_tok" POST "$base" '{"message":"Asked through the web server."}')"
via_pilot="$(nats_cli stream get "KUBEMOOT_REQUEST_${CREW}" --last-for "$request_subject" --json | jq -r '.data' | base64 -d)"
if [ "$(jq -r .principal.id <<<"$via_pilot")" = "$want_id" ]; then pass "(h) the same person through the web server is the same principal as through the door's client"; else
  fail "(h) the same person through the web server is the same principal" "want $want_id, got $(jq -r .principal.id <<<"$via_pilot")"; fi
pilot_plain="$(token_of alice pilot-plain)"
expect "(h) a token from the web server's client without the cross-client scope is refused" 401 "$(api "$pilot_plain" GET "$base")"

# --- (i) two crews behind one door -------------------------------------------------------------
# A conversation belongs to the Moot and its owner, so alice's conversation with crew A can continue
# with crew B and is hers through both; crew C narrows who may ask it to a group no one is in.
step "(i) two crews behind one door, and a crew that narrows"
CREW_B="${CREW}-b"
CREW_C="${CREW}-c"
base_b="/api/v1/discussions/$CREW_B"
base_c="/api/v1/discussions/$CREW_C"
alice_tok="$(token_of alice)"
bob_tok="$(token_of bob)"
crew_names() { api "$1" GET /api/v1/crews >/dev/null; jq -r '.crews[]?.name' "$work/body" | sort | tr '\n' ' '; }
expect "(i) the door lists its crews" 200 "$(api "$alice_tok" GET /api/v1/crews)"
want_crews="$CREW $CREW_B "
if [ "$(crew_names "$alice_tok")" = "$want_crews" ]; then pass "(i) alice is offered the crews she may ask, and not the narrowed one"; else
  fail "(i) alice is offered the crews she may ask" "got: $(crew_names "$alice_tok")"; fi
expect "(i) a crew the door does not serve is not found" 404 "$(api "$alice_tok" POST "/api/v1/discussions/no-such-crew" "$ask")"
expect "(i) crew C refuses alice though the Moot admits her" 403 "$(api "$alice_tok" POST "$base_c" "$ask")"
expect "(i) crew C refuses bob too" 403 "$(api "$bob_tok" POST "$base_c" "$ask")"
expect "(i) crew C refuses a caller with no token" 401 "$(api "" POST "$base_c" "$ask")"
expect "(i) alice continues her conversation with crew B" 200 \
  "$(api "$alice_tok" POST "$base_b" "$(jq -cn --arg c "$conv" '{message: "and you, crew B?", conversationId: $c}')")" "$(head -c 200 "$work/body")"
expect "(i) bob cannot attach to it through crew B" 404 \
  "$(api "$bob_tok" POST "$base_b" "$(jq -cn --arg c "$conv" '{message: "mine now", conversationId: $c}')")"
expect "(i) bob cannot watch it through crew B" 404 "$(api "$bob_tok" GET "$base_b/$conv/stream")"
queued_b="$(nats_cli stream get "KUBEMOOT_REQUEST_${CREW_B}" --last-for "kubemoot.request.${NS}.${CREW_B}.q" --json | jq -r '.data' | base64 -d)"
thread_b="thread-$(cat /proc/sys/kernel/random/uuid)"
start_b="$(jq -cn --arg conv "$conv" --arg thread "$thread_b" --argjson principal "$(jq -c .principal <<<"$queued_b")" '{
  messageId: ("m-" + $thread), threadId: $thread, agentName: "stand-in-coordinator", messageType: "thread_start",
  content: "and you, crew B?", channel: "broadcast", metadata: {conversationId: $conv, userQuery: "and you, crew B?"},
  principal: $principal}')"
nats_cli pub "kubemoot.discuss.${NS}.${CREW_B}.broadcast.${thread_b}" "$start_b" >/dev/null
moot_list() { api "$1" GET /api/v1/conversations >/dev/null; jq -c --arg c "$conv" '[.conversations[]? | select(.conversationId == $c) | .crews | sort] | .[0] // empty' "$work/body"; }
both_listed() { [ "$(moot_list "$alice_tok")" = "[\"$CREW\",\"$CREW_B\"]" ]; }
wait_until "alice's conversation listed with both crews" 60 both_listed
pass "(i) alice's one conversation lists the two crews that answered it"
if [ -z "$(moot_list "$bob_tok")" ]; then pass "(i) bob's list across the Moot never holds alice's conversation"; else
  fail "(i) bob's list across the Moot never holds alice's conversation" "listed: $(cat "$work/body")"; fi

# --- (f) the default Moot: made for a crew with no Moot; a declared Moot may allow anonymous ----
step "(f) the default Moot refuses a caller with no verified identity"
NOMOOT_NS="$NS-nomoot"
ANON_NS="$NS-anon"
DEFAULT_CREW=default-test
ANON_CREW=anon-test
kubectl apply -f - >/dev/null <<MANIFESTS
apiVersion: v1
kind: Namespace
metadata:
  name: $NOMOOT_NS
---
apiVersion: kubemoot.ai/v1alpha1
kind: Crew
metadata:
  name: $DEFAULT_CREW
  namespace: $NOMOOT_NS
spec:
  description: "Identity test crew: no Moot declared, so the operator makes one with identity required."
  discussion:
    enabled: true
---
apiVersion: kubemoot.ai/v1alpha1
kind: Moot
metadata:
  name: $ANON_NS
spec:
  namespacePattern: "*"
  door:
    access:
      allowAnonymous: true
MANIFESTS
# The Moot makes its own namespace; its crew goes in once the Moot has taken it.
wait_until "the Moot $ANON_NS to take its namespace" 120 \
  bash -c "[ \"\$(kubectl get moot $ANON_NS -o jsonpath='{.status.namespace}')\" = $ANON_NS ]"
kubectl apply -f - >/dev/null <<MANIFESTS
apiVersion: kubemoot.ai/v1alpha1
kind: Crew
metadata:
  name: $ANON_CREW
  namespace: $ANON_NS
spec:
  description: "Identity test crew: the Moot allows anonymous callers on purpose."
  discussion:
    enabled: true
MANIFESTS
wait_until "the door of the default Moot of $NOMOOT_NS" 300 \
  kubectl -n "$NOMOOT_NS" wait --for=condition=Available "deployment/moot-door" --timeout=10s
wait_until "the door of $ANON_NS" 300 \
  kubectl -n "$ANON_NS" wait --for=condition=Available "deployment/moot-door" --timeout=10s
DEFAULT_PORT=18444
ANON_PORT=18445
forward "$NOMOOT_NS" moot-door "$DEFAULT_PORT" 443
forward "$ANON_NS" moot-door "$ANON_PORT" 443
status_of() { # NAMESPACE SERVICE CREW PORT TOKEN METHOD: the HTTP status of one call to that crew's discussion route
  local host="${2}.${1}.svc"
  local args=(-sS -m 3 -o /dev/null -w '%{http_code}' --cacert "$work/install-ca.crt"
    --resolve "$host:$4:127.0.0.1" -X "$6")
  [ -z "$5" ] || args+=(-H "Authorization: Bearer $5")
  [ "$6" != POST ] || args+=(-H 'Content-Type: application/json' -d "$ask")
  curl "${args[@]}" "https://$host:$4/api/v1/discussions/$3" 2>/dev/null || true
}
healthy() { # NAMESPACE SERVICE PORT
  curl -s --cacert "$work/install-ca.crt" --resolve "${2}.${1}.svc:$3:127.0.0.1" "https://${2}.${1}.svc:$3/health"
}
wait_until "the port-forward to the door of $NOMOOT_NS" 60 healthy "$NOMOOT_NS" moot-door "$DEFAULT_PORT"
wait_until "the port-forward to the door of $ANON_NS" 60 healthy "$ANON_NS" moot-door "$ANON_PORT"
expect "(f) a question with no token is refused by the default Moot" 401 \
  "$(status_of "$NOMOOT_NS" moot-door "$DEFAULT_CREW" "$DEFAULT_PORT" "" POST)"
expect "(f) listing with no token is refused by the default Moot" 401 \
  "$(status_of "$NOMOOT_NS" moot-door "$DEFAULT_CREW" "$DEFAULT_PORT" "" GET)"
expect "(f) an ID token the default Moot's door does not verify is refused by the default Moot" 401 \
  "$(status_of "$NOMOOT_NS" moot-door "$DEFAULT_CREW" "$DEFAULT_PORT" "$(token_of alice)" POST)"
expect "(f) a question with no token is accepted only because the Moot sets allowAnonymous" 200 \
  "$(status_of "$ANON_NS" moot-door "$ANON_CREW" "$ANON_PORT" "" POST)"
condition_of() { # NAMESPACE KIND NAME TYPE FIELD: one field of a condition
  kubectl -n "$1" get "$2" "$3" -o jsonpath="{.status.conditions[?(@.type==\"$4\")].$5}"
}
reported() { [ -n "$(condition_of "$ANON_NS" moot "$ANON_NS" Authentication reason)" ] && [ -n "$(condition_of "$NOMOOT_NS" crew "$DEFAULT_CREW" Moot reason)" ]; }
wait_until "the conditions" 60 reported
expect "(f) the Moot with allowAnonymous reports anonymous" "False Anonymous" \
  "$(condition_of "$ANON_NS" moot "$ANON_NS" Authentication status) $(condition_of "$ANON_NS" moot "$ANON_NS" Authentication reason)"
expect "(f) the crew reports the Moot the operator made" "True InMoot" \
  "$(condition_of "$NOMOOT_NS" crew "$DEFAULT_CREW" Moot status) $(condition_of "$NOMOOT_NS" crew "$DEFAULT_CREW" Moot reason)"
expect "(f) the Moot reports its door address" "http://moot-door.${NS}.svc.cluster.local" \
  "$(kubectl get moot "$NS" -o jsonpath='{.status.doorAddress}')"

echo
if [ "$failures" -eq 0 ]; then echo "two-person test: all assertions passed"; else echo "two-person test: $failures failed"; exit 1; fi
