#!/usr/bin/env bash
# Render tests for the install mode (global.mode: demo | production, default demo): the group of
# defaults each mode sets, and that an explicit value beats the mode in either direction. Also the
# plain demo render a kind install gets (no value but the quickstart's own). Needs helm and yq.
# Run from anywhere: operator/chart/test-install-mode.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
# A model server makes the chart render the scheduling namespace and its Moot.
render() { helm template km "$chart" --namespace km-system --set dashboard.enabled=true --set modelServers[0].name=o --set modelServers[0].type=ollama --set modelServers[0].endpoint=http://o:11434 "$@"; }
# rejects <message fragment> <helm args>: the render must fail with the message.
rejects() {
  local want="$1" out
  shift
  if out="$(render "$@" 2>&1)"; then fail "expected a failure containing: $want"; fi
  grep -qF -- "$want" <<<"$out" || fail "failure does not contain '$want': $out"
}
# pick <rendered> <kind> <name> <yq path>
pick() { yq -N "select(.kind == \"$2\" and .metadata.name == \"$3\") | $4" <<<"$1"; }
count() { yq -N "select(.kind == \"$2\" and .metadata.name == \"$3\") | .kind" <<<"$1" | grep -c . || true; }
# dash <rendered> <env name>: a dashboard container variable.
dash() { yq -N "select(.kind == \"Deployment\" and .metadata.name == \"km-dashboard\") | .spec.template.spec.containers[0].env[] | select(.name == \"$2\") | .value" <<<"$1"; }
# liaison <rendered> <env name>
liaison() { yq -N "select(.kind == \"Deployment\" and .metadata.name == \"km-kubemoot-operator-liaison\") | .spec.template.spec.containers[0].env[] | select(.name == \"$2\") | .value" <<<"$1"; }
anon() { yq -N 'select(.kind == "Moot") | .spec.door.access.allowAnonymous' <<<"$1"; }
reader=km-kubemoot-operator-conversation-access
control=km-kubemoot-operator-conversation-control
glass=km-kubemoot-operator-bus-breakglass
natsmon=km-kubemoot-operator-nats-monitoring

# ---- demo (the default) ------------------------------------------------------
for out in "$(render)" "$(render --set global.mode=demo)"; do
  # The installer holds the audited cross-person roles and break-glass; both roles always ship.
  [ "$(count "$out" ClusterRole kubemoot-conversation-reader)" = 1 ] || fail "demo: the reader role is missing"
  [ "$(count "$out" ClusterRole kubemoot-conversation-controller)" = 1 ] || fail "demo: the controller role is missing"
  [ "$(pick "$out" ClusterRoleBinding "$reader" '.roleRef.name')" = kubemoot-conversation-reader ] || fail "demo: the reader role is unbound"
  [ "$(pick "$out" ClusterRoleBinding "$control" '.roleRef.name')" = kubemoot-conversation-controller ] || fail "demo: the controller role is unbound"
  [ "$(pick "$out" ClusterRoleBinding "$glass" '.subjects[0].name')" = system:masters ] || fail "demo: break-glass is not bound to the installer"
  [ "$(pick "$out" ClusterRoleBinding "$reader" '.subjects[0].kind')" = Group ] || fail "demo: the binding subject is not a Group"
  [ "$(anon "$out")" = true ] || fail "demo: the Moot refuses anonymous callers"
  [ "$(dash "$out" KUBEMOOT_DASHBOARD_ANONYMOUS_READ_ONLY)" = true ] || fail "demo: dashboard anonymous read-only is off"
  [ "$(dash "$out" KUBEMOOT_DASHBOARD_CREW_NAMESPACE_DISCOVERY)" = true ] || fail "demo: crew namespace discovery is off"
  [ "$(liaison "$out" ACCESS_TOKEN_REVIEW)" = "" ] || fail "demo: the liaison checks Kubernetes tokens"
  [ "$(count "$out" NetworkPolicy "$natsmon")" = 0 ] || fail "demo: the NATS monitoring policy renders"
  [ "$(yq -N 'select(.kind == "Deployment" and .metadata.labels["control-plane"] == "controller-manager") | .spec.template.spec.containers[0].env[] | select(.name == "KUBEMOOT_NETPOL_ENABLED") | .value' <<<"$out")" = true ] \
    || fail "demo: Kubemoot's generated network policies are off"
  [ "$(count "$out" Role km-kubemoot-operator-catalog-reader)" = 1 ] || fail "demo: the shared catalog is not readable"
  [ "$(yq -N 'select(.kind == "ClusterRole" and .metadata.name == "km-dashboard-reader") | .kind' <<<"$out")" = ClusterRole ] || fail "demo: the dashboard reader role is missing"
done

# A plain demo install needs no value of the mode's: the render above used none (helm template with defaults).
# The subjects are the installer's to name.
out="$(render --set 'access.subjects[0].kind=User' --set 'access.subjects[0].name=ada')"
[ "$(pick "$out" ClusterRoleBinding "$reader" '.subjects[0].kind + "/" + .subjects[0].name')" = User/ada ] || fail "access.subjects is not used"
rejects "a ServiceAccount needs a namespace" --set 'access.subjects[0].kind=ServiceAccount' --set 'access.subjects[0].name=bot'

# ---- production --------------------------------------------------------------
prod="$(render --set global.mode=production)"
[ "$(count "$prod" ClusterRole kubemoot-conversation-reader)" = 1 ] || fail "production: the reader role is not shipped"
[ "$(count "$prod" ClusterRole kubemoot-conversation-controller)" = 1 ] || fail "production: the controller role is not shipped"
[ "$(count "$prod" ClusterRole "$glass")" = 1 ] || fail "production: the break-glass role is not shipped"
[ "$(count "$prod" ClusterRoleBinding "$reader")" = 0 ] || fail "production: the reader role is bound"
[ "$(count "$prod" ClusterRoleBinding "$control")" = 0 ] || fail "production: the controller role is bound"
[ "$(count "$prod" ClusterRoleBinding "$glass")" = 0 ] || fail "production: break-glass is bound"
[ "$(anon "$prod")" = false ] || fail "production: the Moot allows anonymous callers"
[ "$(dash "$prod" KUBEMOOT_DASHBOARD_ANONYMOUS_READ_ONLY)" = false ] || fail "production: dashboard anonymous read-only is on"
[ "$(dash "$prod" KUBEMOOT_DASHBOARD_CREW_NAMESPACE_DISCOVERY)" = false ] || fail "production: crew namespace discovery is on"
[ "$(count "$prod" ClusterRole km-dashboard-reader)" = 0 ] || fail "production: the dashboard's anonymous read role renders"
grep -q 'KUBEMOOT_DASHBOARD_TRUSTED_PROXY' <<<"$prod" && fail "production: the dashboard trusts a proxy"
[ "$(liaison "$prod" ACCESS_TOKEN_REVIEW)" = true ] || fail "production: the liaison does not check Kubernetes tokens"
[ "$(liaison "$prod" ACCESS_ALLOW_ANONYMOUS)" = false ] || fail "production: the liaison accepts anonymous callers"
# The shared catalog stays readable, and the credential lifetime does not change with the mode.
[ "$(count "$prod" Role km-kubemoot-operator-catalog-reader)" = 1 ] || fail "production: the shared catalog is not readable"
diff <(grep -i "ttl\|lifetime" <<<"$(render)" | sort) <(grep -i "ttl\|lifetime" <<<"$prod" | sort) >/dev/null || fail "a credential lifetime differs between the modes"
# NATS monitoring: a policy in the NATS namespace, closing 8222 to all but Kubemoot and the NATS pods.
[ "$(pick "$prod" NetworkPolicy "$natsmon" .metadata.namespace)" = nats ] || fail "production: no NATS monitoring policy in the nats namespace"
[ "$(pick "$prod" NetworkPolicy "$natsmon" '.spec.ingress[0].ports | map(.port) | join(",")')" = "1,8223" ] || fail "production: the other NATS ports are not left open"
[ "$(pick "$prod" NetworkPolicy "$natsmon" '.spec.ingress[1].ports[0].port')" = 8222 ] || fail "production: the monitoring rule is not for port 8222"
[ "$(pick "$prod" NetworkPolicy "$natsmon" '.spec.ingress[1].from | length')" = 3 ] || fail "production: the monitoring peers are not the nats pods, the operator and the dashboard"
out="$(render --set global.mode=production --set 'security.networkPolicies.natsMonitoring.allowFrom[0].namespaceSelector.matchLabels.team=obs')"
[ "$(pick "$out" NetworkPolicy "$natsmon" '.spec.ingress[1].from | length')" = 4 ] || fail "natsMonitoring.allowFrom is not added"
out="$(render --set global.mode=production --set nats.url=nats://bus.messaging.svc.cluster.local:4222)"
[ "$(pick "$out" NetworkPolicy "$natsmon" .metadata.namespace)" = messaging ] || fail "the NATS namespace is not read from nats.url"
rejects "needs nats.url to name the service" --set global.mode=production --set nats.url=nats://localhost:4222

# The liaison never trusts a network position in production: kubernetesTokens off needs a token.
rejects "must not trust a caller by its network position" --set global.mode=production --set liaison.auth.kubernetesTokens=false
out="$(render --set global.mode=production --set liaison.auth.kubernetesTokens=false --set liaison.auth.token=s3cret)"
[ "$(liaison "$out" ACCESS_TOKEN_REVIEW)" = "" ] || fail "production: a token with kubernetesTokens=false still checks Kubernetes tokens"
out="$(render --set global.mode=production --set liaison.auth.kubernetesTokens=false --set liaison.auth.existingSecret=mine)"
[ "$(count "$out" Deployment km-kubemoot-operator-liaison)" = 1 ] || fail "production: a token Secret is refused"

# ---- an explicit value beats the mode, either way ----------------------------
out="$(render --set global.mode=production --set schedulingCrew.allowAnonymous=true --set access.conversations.bind=true \
  --set access.breakGlass.bind=true --set dashboard.auth.anonymousReadOnly=true --set dashboard.rbac.crewNamespaceDiscovery=true \
  --set security.networkPolicies.natsMonitoring.enabled=false)"
[ "$(anon "$out")" = true ] || fail "explicit allowAnonymous=true lost to production"
[ "$(count "$out" ClusterRoleBinding "$reader")" = 1 ] || fail "explicit conversations.bind=true lost to production"
[ "$(count "$out" ClusterRoleBinding "$control")" = 1 ] || fail "explicit conversations.bind=true lost to production (controller)"
[ "$(count "$out" ClusterRoleBinding "$glass")" = 1 ] || fail "explicit breakGlass.bind=true lost to production"
[ "$(dash "$out" KUBEMOOT_DASHBOARD_ANONYMOUS_READ_ONLY)" = true ] || fail "explicit anonymousReadOnly=true lost to production"
[ "$(dash "$out" KUBEMOOT_DASHBOARD_CREW_NAMESPACE_DISCOVERY)" = true ] || fail "explicit crewNamespaceDiscovery=true lost to production"
[ "$(count "$out" NetworkPolicy "$natsmon")" = 0 ] || fail "explicit natsMonitoring.enabled=false lost to production"
out="$(render --set schedulingCrew.allowAnonymous=false --set access.conversations.bind=false --set access.breakGlass.bind=false \
  --set dashboard.auth.anonymousReadOnly=false --set dashboard.rbac.crewNamespaceDiscovery=false --set liaison.auth.kubernetesTokens=true \
  --set security.networkPolicies.natsMonitoring.enabled=true --set security.networkPolicies.enabled=false)"
[ "$(anon "$out")" = false ] || fail "explicit allowAnonymous=false lost to demo"
[ "$(count "$out" ClusterRoleBinding "$reader")" = 0 ] || fail "explicit conversations.bind=false lost to demo"
[ "$(count "$out" ClusterRoleBinding "$glass")" = 0 ] || fail "explicit breakGlass.bind=false lost to demo"
[ "$(dash "$out" KUBEMOOT_DASHBOARD_ANONYMOUS_READ_ONLY)" = false ] || fail "explicit anonymousReadOnly=false lost to demo"
[ "$(dash "$out" KUBEMOOT_DASHBOARD_CREW_NAMESPACE_DISCOVERY)" = false ] || fail "explicit crewNamespaceDiscovery=false lost to demo"
[ "$(liaison "$out" ACCESS_TOKEN_REVIEW)" = true ] || fail "explicit kubernetesTokens=true lost to demo"
# security.networkPolicies.enabled=false turns every policy off, the NATS one included.
[ "$(count "$out" NetworkPolicy "$natsmon")" = 0 ] || fail "networkPolicies.enabled=false still renders the NATS policy"

# ---- unexpected input -------------------------------------------------------
rejects "global.mode must be demo or production" --set global.mode=strict
rejects "global.mode must be demo or production" --set global.mode=Production
echo "ok: install mode render tests"
