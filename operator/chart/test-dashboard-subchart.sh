#!/usr/bin/env bash
# Render tests for the dashboard subchart inside the operator chart. Needs helm and yq.
# Run from anywhere: operator/chart/test-dashboard-subchart.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
render() { helm template "$@" "$chart"; }

# Default: no dashboard objects.
out="$(render kubemoot-operator)"
grep -q 'component: dashboard' <<<"$out" && fail "default render contains dashboard objects"
grep -q 'kubemoot-dashboard-reader' <<<"$out" && fail "default render contains the dashboard ClusterRole"

# Enabled: dashboard Deployment, Service, ServiceAccount, ClusterRole, no route.
out="$(render kubemoot-operator --set dashboard.enabled=true)"
for kind in Deployment Service ServiceAccount ClusterRole ClusterRoleBinding; do
  n="$(yq -N "select(.kind == \"$kind\" and .metadata.name == \"kubemoot-operator-dashboard*\")" <<<"$out" | grep -c '^kind:' || true)"
  [ "$n" -ge 1 ] || fail "enabled render has no dashboard $kind"
done
grep -q 'kind: HTTPRoute' <<<"$out" && fail "route must stay off by default"

# The dashboard never writes to Kubernetes: every ClusterRole and Role it renders holds get, list
# and watch and nothing else, none grants a wildcard verb, and the one exception is the right to
# create TokenReviews (checking a pasted bearer token at sign-in). A create, update, patch,
# delete or "*" anywhere else fails here.
TOKEN_REVIEW_RULE='authentication.k8s.io/tokenreviews:create'
only_read_verbs() {
  local label="$1" manifests="$2" rules line verbs verb n=0
  rules="$(yq -N 'select(.kind == "ClusterRole" or .kind == "Role") | .rules[] | (.apiGroups | join(",")) + "/" + (.resources | join(",")) + ":" + (.verbs | join(","))' <<<"$manifests")"
  [ -n "$rules" ] || fail "$label renders no RBAC rules to check"
  while IFS= read -r line; do
    n=$((n+1))
    [ "$line" = "$TOKEN_REVIEW_RULE" ] && continue
    verbs="${line##*:}"
    for verb in ${verbs//,/ }; do
      case "$verb" in get|list|watch) ;; *) fail "$label RBAC rule '$line' grants '$verb'; the dashboard only reads (get, list, watch) and creates TokenReviews" ;; esac
    done
  done <<<"$rules"
}
dash_only() { yq -N 'select((.kind == "ClusterRole" or .kind == "Role") and .metadata.name == "*dashboard*")' <<<"$1"; }
only_read_verbs "operator chart dashboard" "$(dash_only "$out")"
only_read_verbs "standalone dashboard chart" "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard")"
only_read_verbs "standalone dashboard chart, anonymous read-only" "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard" --set auth.anonymousReadOnly=true)"
only_read_verbs "workshop dashboard" "$(dash_only "$(render kubemoot-operator --set dashboard.enabled=true --set dashboard.workshop.enabled=true)")"
# In production mode the dashboard asks the least; in demo mode (the default) discovery and anonymous read-only are on.
# Namespace discovery is on in demo: the ServiceAccount creates TokenReviews and lists Crews (to name
# the candidate namespaces, each checked with the person's own token), and holds nothing more.
dashboard_rules() { yq -N 'select(.kind == "ClusterRole") | .rules[] | (.apiGroups | join(",")) + "/" + (.resources | join(",")) + ":" + (.verbs | join(","))'; }
default_rules="$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard" --set global.mode=production --set rbac.crewNamespaceDiscovery=true | dashboard_rules)"
[ "$default_rules" = "$(printf '%s\n%s' "$TOKEN_REVIEW_RULE" 'kubemoot.ai/crews:list')" ] || fail "the default dashboard ServiceAccount holds more than TokenReview create and list on crews: $default_rules"
only_read_verbs "standalone dashboard chart, namespace discovery" "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard")"
# The dashboard's Kubemoot read rule names every shipped CRD kind and holds no wildcard, in the standalone and
# the workshop ClusterRoles.
crds="$(ls "$here"/kubemoot-operator/crds/kubemoot.ai_*.yaml | sed 's|.*/kubemoot.ai_||; s|.yaml$||' | sort | tr '\n' ',')"
for manifests in "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard" --set auth.anonymousReadOnly=true)" \
  "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard" --set workshop.enabled=true)"; do
  have="$(yq -N 'select(.kind == "ClusterRole") | .rules[] | select(.apiGroups[0] == "kubemoot.ai" and (.resources | length) > 1) | .resources[]' <<<"$manifests" | sort -u | tr '\n' ',')"
  [ "$have" = "$crds" ] || fail "the dashboard's Kubemoot kinds differ from the shipped CRDs: have $have, want $crds"
done
# Turned off, the ServiceAccount can only create TokenReviews: people read with their own token.
off_rules="$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard" --set global.mode=production | dashboard_rules)"
[ "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard" --set rbac.crewNamespaceDiscovery=false --set auth.anonymousReadOnly=false | dashboard_rules)" = "$TOKEN_REVIEW_RULE" ] || fail "explicit false values lost to demo mode"
[ "$off_rules" = "$TOKEN_REVIEW_RULE" ] || fail "with discovery off the dashboard ServiceAccount holds more than TokenReview create: $off_rules"
anon_rules="$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard" --set auth.anonymousReadOnly=true | yq -N 'select(.kind == "ClusterRole") | .rules[] | (.resources | join(","))')"
grep -q 'kubemoot.ai' <<<"$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard" --set auth.anonymousReadOnly=true | yq -N 'select(.kind == "ClusterRole") | .rules[].apiGroups[]')" \
  || fail "anonymous read-only mode renders no read rule for Kubemoot kinds ($anon_rules)"
# The check itself must be able to fail: a write rule added through values is caught.
if (only_read_verbs "injected" "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard" --set auth.anonymousReadOnly=true \
  --set 'rbac.clusterRole.rules[0].apiGroups[0]=kubemoot.ai' --set 'rbac.clusterRole.rules[0].resources[0]=crews' \
  --set 'rbac.clusterRole.rules[0].verbs[0]=delete')") >/dev/null 2>&1; then
  fail "the read-only RBAC check accepted a delete verb"
fi
# The public origin reaches the Deployment as adapter-node's ORIGIN, and forwarded headers can be trusted instead.
env_of() { yq -N "select(.kind == \"Deployment\") | .spec.template.spec.containers[0].env[] | select(.name == \"$2\") | .value" <<<"$1"; }
[ "$(env_of "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard" --set auth.origin=https://dash.example.test)" ORIGIN)" = "https://dash.example.test" ] || fail "auth.origin did not reach the Deployment as ORIGIN"
[ -z "$(env_of "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard")" ORIGIN)" ] || fail "ORIGIN is set by default"
[ "$(env_of "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard" --set auth.trustForwardedHeaders=true)" HOST_HEADER)" = "x-forwarded-host" ] || fail "auth.trustForwardedHeaders did not set HOST_HEADER"
# metrics.prometheusUrl reaches the Deployment as the accelerator metrics source, and is unset by default
[ -z "$(env_of "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard")" KUBEMOOT_DASHBOARD_PROMETHEUS_URL)" ] || fail "the metrics source is set by default"
[ "$(env_of "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard" --set metrics.prometheusUrl=http://prom.example.test:9090)" KUBEMOOT_DASHBOARD_PROMETHEUS_URL)" = "http://prom.example.test:9090" ] || fail "metrics.prometheusUrl did not reach the Deployment"
[ "$(env_of "$(render kubemoot-operator --set dashboard.enabled=true --set dashboard.metrics.prometheusUrl=http://prom.example.test:9090)" KUBEMOOT_DASHBOARD_PROMETHEUS_URL)" = "http://prom.example.test:9090" ] || fail "dashboard.metrics.prometheusUrl did not reach the operator chart's dashboard"
# Sign-in settings reach the Deployment, and anonymous viewing is off unless asked for.
anon_env() { yq -N 'select(.kind == "Deployment") | .spec.template.spec.containers[0].env[] | select(.name == "KUBEMOOT_DASHBOARD_ANONYMOUS_READ_ONLY") | .value' <<<"$1"; }
[ "$(anon_env "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard")")" = "true" ] || fail "anonymous read-only is not on in demo mode"
[ "$(anon_env "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard" --set global.mode=production)")" = "false" ] || fail "anonymous read-only is not off in production mode"
[ "$(anon_env "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard" --set global.mode=production --set auth.anonymousReadOnly=true)")" = "true" ] || fail "explicit anonymousReadOnly lost to production mode"
[ "$(anon_env "$(render kubemoot-operator --set dashboard.enabled=true --set global.mode=production)")" = "false" ] || fail "global.mode did not reach the operator chart's dashboard"
[ "$(anon_env "$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard" --set auth.anonymousReadOnly=true)")" = "true" ] || fail "auth.anonymousReadOnly did not reach the Deployment"
# The dashboard Deployments carry no variable that turns writes back on.
if grep -q 'KUBEMOOT_DASHBOARD_READ_ONLY' <<<"$out"; then fail "a dashboard Deployment still sets the removed read-only switch"; fi

# Names are unique across kinds and unique between two releases (cluster-scoped names).
dups="$(yq -N '.kind + "/" + .metadata.name' <<<"$out" | sort | uniq -d)"
[ -z "$dups" ] || fail "duplicate objects: $dups"
a="$(render rel-a --set dashboard.enabled=true | yq -N 'select(.kind == "ClusterRole") | .metadata.name' | grep dashboard)"
b="$(render rel-b --set dashboard.enabled=true | yq -N 'select(.kind == "ClusterRole") | .metadata.name' | grep dashboard)"
[ "$a" != "$b" ] || fail "two releases share the dashboard ClusterRole name $a"

# global.* flows to the subchart.
out="$(render kubemoot-operator --set dashboard.enabled=true --set global.imageRegistry=mirror.example/km \
  --set 'global.imagePullSecrets[0].name=pull')"
grep -q 'image: mirror.example/km/dashboard:' <<<"$out" || fail "global.imageRegistry did not reach the dashboard image"
n="$(yq -N 'select(.kind == "Deployment") | .spec.template.spec.imagePullSecrets[0].name' <<<"$out" | grep -c '^pull$')"
[ "$n" -ge 2 ] || fail "global.imagePullSecrets did not reach the operator and dashboard Deployments"

# Workshop instance: off by default, and the default render has none of its objects.
out="$(render kubemoot-operator --set dashboard.enabled=true)"
grep -q 'dashboard-workshop' <<<"$out" && fail "workshop objects rendered without dashboard.workshop.enabled"

# Workshop on: its own Deployment, Service, ServiceAccount, ClusterRole and binding, the
# same image as the main dashboard, scoped by environment, read verbs only.
out="$(render kubemoot-operator --set dashboard.enabled=true --set dashboard.workshop.enabled=true \
  --set dashboard.workshop.namespaceSelector=team=on --set dashboard.workshop.infraNamespace=moot)"
for kind in Deployment Service ServiceAccount ClusterRole ClusterRoleBinding; do
  n="$(yq -N "select(.kind == \"$kind\" and .metadata.name == \"kubemoot-operator-dashboard-workshop*\")" <<<"$out" | grep -c '^kind:' || true)"
  [ "$n" -ge 1 ] || fail "workshop render has no $kind"
done
dups="$(yq -N '.kind + "/" + .metadata.name' <<<"$out" | sort | uniq -d)"
[ -z "$dups" ] || fail "workshop render has duplicate objects: $dups"
main_image="$(yq -N 'select(.kind == "Deployment" and .metadata.name == "kubemoot-operator-dashboard") | .spec.template.spec.containers[0].image' <<<"$out")"
ws_image="$(yq -N 'select(.kind == "Deployment" and .metadata.name == "kubemoot-operator-dashboard-workshop") | .spec.template.spec.containers[0].image' <<<"$out")"
[ -n "$main_image" ] && [ "$main_image" = "$ws_image" ] || fail "workshop image '$ws_image' differs from the dashboard image '$main_image'"
ws_env() { yq -N "select(.kind == \"Deployment\" and .metadata.name == \"kubemoot-operator-dashboard-workshop\") | .spec.template.spec.containers[0].env[] | select(.name == \"$1\") | .value" <<<"$out"; }
[ "$(ws_env KUBEMOOT_DASHBOARD_NAMESPACE_SELECTOR)" = "team=on" ] || fail "workshop selector not set"
[ "$(ws_env KUBEMOOT_DASHBOARD_INFRA_NAMESPACE)" = "moot" ] || fail "workshop infra namespace not set"
main_sel="$(yq -N 'select(.kind == "Service" and .metadata.name == "kubemoot-operator-dashboard") | .spec.selector["app.kubernetes.io/name"]' <<<"$out")"
# A read-only root filesystem needs a writable /tmp: the image's start-up writes there, and a
# workshop pod without it crash-loops. Both Deployments mount one.
for d in kubemoot-operator-dashboard kubemoot-operator-dashboard-workshop; do
  ro="$(yq -N "select(.kind == \"Deployment\" and .metadata.name == \"$d\") | .spec.template.spec.containers[0].securityContext.readOnlyRootFilesystem" <<<"$out")"
  tmp_mount="$(yq -N "select(.kind == \"Deployment\" and .metadata.name == \"$d\") | .spec.template.spec.containers[0].volumeMounts[] | select(.mountPath == \"/tmp\") | .name" <<<"$out")"
  [ -n "$tmp_mount" ] || fail "$d mounts nothing at /tmp (readOnlyRootFilesystem: $ro)"
  tmp_vol="$(yq -N "select(.kind == \"Deployment\" and .metadata.name == \"$d\") | .spec.template.spec.volumes[] | select(.name == \"$tmp_mount\") | .emptyDir | has(\"sizeLimit\")" <<<"$out")"
  [ "$tmp_vol" = "true" ] || fail "$d has no size-limited emptyDir behind /tmp"
done
# Both Deployments take the install CA (the workshop instance offers sign-in for asking, which
# makes the same verified calls): with one configured both carry the variable, mount and volume,
# and without it neither does.
ca_parts() {
  local dep
  dep="$(yq -N "select(.kind == \"Deployment\" and .metadata.name == \"$2\")" <<<"$1")"
  yq -N '.spec.template.spec | [
    (.containers[0].env[] | select(.name == "KUBEMOOT_DASHBOARD_CA_FILE") | .value),
    (.containers[0].volumeMounts[] | select(.name == "install-ca") | .mountPath),
    (.volumes[] | select(.name == "install-ca") | .configMap.name)] | join(" ")' <<<"$dep"
}
with_ca="$(render kubemoot-operator --set dashboard.enabled=true --set dashboard.workshop.enabled=true --set global.installCA.configMap=test-ca)"
without_ca="$(render kubemoot-operator --set dashboard.enabled=true --set dashboard.workshop.enabled=true \
  --set global.installCA.configMap= --set dashboard.installCA.configMap=)"
for d in kubemoot-operator-dashboard kubemoot-operator-dashboard-workshop; do
  have="$(ca_parts "$with_ca" "$d")"
  [ "$have" = "/etc/kubemoot/ca/ca.crt /etc/kubemoot/ca test-ca" ] || fail "$d install CA env, mount and volume are '$have'"
  have="$(ca_parts "$without_ca" "$d")"
  [ -z "$have" ] || fail "$d carries install CA parts with none configured: '$have'"
done
ws_sel="$(yq -N 'select(.kind == "Service" and .metadata.name == "kubemoot-operator-dashboard-workshop") | .spec.selector["app.kubernetes.io/name"]' <<<"$out")"
[ "$main_sel" != "$ws_sel" ] || fail "workshop and dashboard Services select the same pods"
verbs="$(yq -N 'select(.kind == "ClusterRole" and .metadata.name == "kubemoot-operator-dashboard-workshop-reader") | .rules[].verbs[]' <<<"$out" | sort -u | tr '\n' ' ')"
case "$verbs" in "get list watch ") ;; *) fail "workshop ClusterRole verbs are '$verbs', want only get list watch" ;; esac
# Captured first: a pipe into grep -q can fail with SIGPIPE under pipefail, which would
# make these "must not match" checks pass when they should fail.
resources="$(yq -N 'select(.kind == "ClusterRole" and .metadata.name == "kubemoot-operator-dashboard-workshop-reader") | .rules[].resources[]' <<<"$out")"
if grep -qx 'secrets' <<<"$resources"; then fail "workshop ClusterRole can read Secrets"; fi
if grep -qx 'pods' <<<"$resources"; then fail "workshop ClusterRole reads pods cluster-wide"; fi
[ "$(yq -N 'select(.kind == "Role" and .metadata.name == "kubemoot-operator-dashboard-workshop-pods") | .metadata.namespace' <<<"$out")" = "moot" ] \
  || fail "workshop pod Role is not in the infra namespace"
# The main dashboard is untouched by the option.
a="$(render kubemoot-operator --set dashboard.enabled=true | yq -N 'select(.metadata.name == "kubemoot-operator-dashboard*" and .metadata.name != "*-workshop*")')"
b="$(yq -N 'select(.metadata.name == "kubemoot-operator-dashboard*" and .metadata.name != "*-workshop*")' <<<"$out")"
[ "$a" = "$b" ] || fail "enabling the workshop changed the main dashboard objects"
# An empty selector would show every namespace: the chart refuses it.
render kubemoot-operator --set dashboard.enabled=true --set dashboard.workshop.enabled=true \
  --set dashboard.workshop.namespaceSelector= >/dev/null 2>&1 && fail "empty workshop selector was accepted"

# kubemoot-viewer: anyone with `view` reads Kubemoot resources. It joins view, edit and admin by
# the standard aggregation labels, names every CRD kind (and only kinds: no wildcard, which would
# also reach the audited crews/conversations subresource), and holds read verbs only.
viewer="$(render kubemoot-operator | yq -N 'select(.kind == "ClusterRole" and .metadata.name == "kubemoot-viewer")')"
[ -n "$viewer" ] || fail "the chart renders no kubemoot-viewer ClusterRole"
for target in view edit admin; do
  [ "$(yq -N ".metadata.labels[\"rbac.authorization.k8s.io/aggregate-to-$target\"]" <<<"$viewer")" = "true" ] || fail "kubemoot-viewer is not aggregated to $target"
done
viewer_verbs="$(yq -N '.rules[].verbs[]' <<<"$viewer" | sort -u | tr '\n' ' ')"
[ "$viewer_verbs" = "get list watch " ] || fail "kubemoot-viewer verbs are '$viewer_verbs', want only get list watch"
viewer_groups="$(yq -N '.rules[].apiGroups[]' <<<"$viewer" | sort -u | tr '\n' ' ')"
[ "$viewer_groups" = "kubemoot.ai " ] || fail "kubemoot-viewer reaches '$viewer_groups', want only kubemoot.ai"
viewer_resources="$(yq -N '.rules[].resources[]' <<<"$viewer")"
if grep -q '[*/]' <<<"$viewer_resources"; then fail "kubemoot-viewer names a wildcard or subresource"; fi
for crd in "$chart"/crds/*.yaml; do
  plural="$(yq -N '.spec.names.plural' "$crd")"
  grep -qx "$plural" <<<"$viewer_resources" || fail "kubemoot-viewer does not read $plural"
done
# The check must be able to fail: a write verb added to the rendered role is caught.
bad="$(yq -N '.rules[0].verbs += ["delete"]' <<<"$viewer" | yq -N '.rules[].verbs[]' | sort -u | tr '\n' ' ')"
[ "$bad" != "get list watch " ] || fail "the viewer verbs check accepted a delete verb"

# kubemoot-operator-reader: what the operator page reads beyond `view` (CRDs and the leader lease).
# Read verbs only, never aggregated into the built-in roles, and no wildcard.
reader="$(render kubemoot-operator | yq -N 'select(.kind == "ClusterRole" and .metadata.name == "kubemoot-operator-reader")')"
[ -n "$reader" ] || fail "the chart renders no kubemoot-operator-reader ClusterRole"
reader_verbs="$(yq -N '.rules[].verbs[]' <<<"$reader" | sort -u | tr '\n' ' ')"
[ "$reader_verbs" = "get list watch " ] || fail "kubemoot-operator-reader verbs are '$reader_verbs', want only get list watch"
reader_rules="$(yq -N '.rules[] | (.apiGroups | join(",")) + "/" + (.resources | join(","))' <<<"$reader" | sort | tr '\n' ' ')"
[ "$reader_rules" = "apiextensions.k8s.io/customresourcedefinitions coordination.k8s.io/leases " ] || fail "kubemoot-operator-reader reads '$reader_rules'"
if yq -N '.metadata.labels | keys | .[]' <<<"$reader" | grep -q 'rbac.authorization.k8s.io/aggregate-to'; then fail "kubemoot-operator-reader is aggregated into a built-in role"; fi
bad="$(yq -N '.rules[0].verbs += ["delete"]' <<<"$reader" | yq -N '.rules[].verbs[]' | sort -u | tr '\n' ' ')"
[ "$bad" != "get list watch " ] || fail "the operator reader verbs check accepted a delete verb"

# yq's == matches a trailing * as a glob in the selectors below.
# OIDC sign-in (auth.oidc): off renders nothing of it; on renders oauth2-proxy pinned by digest,
# a headless Service of its pod addresses, and a NetworkPolicy that lets only the proxy reach the
# dashboard; the route then goes to the proxy; the chart holds no secret value.
dash="$here/../../dashboard/charts/kubemoot-dashboard"
oidc_set=(--set auth.oidc.enabled=true --set auth.oidc.issuerUrl=https://idp.example.test --set auth.oidc.clientId=kubemoot
  --set auth.oidc.redirectUrl=https://dash.example.test/dashboard/oauth2/callback --set auth.oidc.existingSecret=dash-oidc --set gateway.enabled=true)
off="$(helm template x "$dash" --set gateway.enabled=true)"
if grep -qiE 'oauth2|NetworkPolicy|TRUSTED_PROXY' <<<"$off"; then fail "OIDC objects or settings render with auth.oidc off"; fi
[ "$(yq -N 'select(.kind == "HTTPRoute") | .spec.rules[0].backendRefs[0].name' <<<"$off")" = "x-kubemoot-dashboard" ] || fail "the route does not go to the dashboard when OIDC is off"
on="$(helm template x "$dash" "${oidc_set[@]}")"
for kind in Deployment Service NetworkPolicy; do
  n="$(yq -N "select(.kind == \"$kind\" and .metadata.name == \"x-kubemoot-dashboard-*\")" <<<"$on" | grep -c '^kind:' || true)"
  [ "$n" -ge 1 ] || fail "OIDC render has no proxy $kind"
done
proxy_image="$(yq -N 'select(.kind == "Deployment" and .metadata.name == "x-kubemoot-dashboard-oidc") | .spec.template.spec.containers[0].image' <<<"$on")"
grep -qE '^quay.io/oauth2-proxy/oauth2-proxy:v[0-9.]+@sha256:[0-9a-f]{64}$' <<<"$proxy_image" || fail "the proxy image is not pinned by digest: $proxy_image"
[ "$(yq -N 'select(.kind == "HTTPRoute") | .spec.rules[0].backendRefs[0].name' <<<"$on")" = "x-kubemoot-dashboard-oidc" ] || fail "the route does not go to the proxy when OIDC is on"
[ "$(yq -N 'select(.kind == "NetworkPolicy") | .spec.ingress[0].from[0].podSelector.matchLabels["app.kubernetes.io/name"]' <<<"$on")" = "kubemoot-dashboard-oidc" ] || fail "the NetworkPolicy does not admit the proxy"
[ "$(yq -N 'select(.kind == "NetworkPolicy") | .spec.ingress | length' <<<"$on")" = "1" ] || fail "the NetworkPolicy admits more than the proxy"
[ "$(yq -N 'select(.kind == "NetworkPolicy") | .spec.podSelector.matchLabels["app.kubernetes.io/name"]' <<<"$on")" = "kubemoot-dashboard" ] || fail "the NetworkPolicy does not select the dashboard pods"
[ "$(yq -N 'select(.kind == "Service" and .metadata.name == "x-kubemoot-dashboard-oidc-pods") | .spec.clusterIP' <<<"$on")" = "None" ] || fail "the proxy pod-address Service is not headless"
[ "$(env_of "$on" KUBEMOOT_DASHBOARD_TRUSTED_PROXY)" = "true" ] || fail "OIDC did not turn on the trusted proxy"
[ "$(env_of "$on" KUBEMOOT_DASHBOARD_TRUSTED_PROXY_HOST)" = "x-kubemoot-dashboard-oidc-pods.default.svc" ] || fail "the trusted proxy host is wrong"
# The two secrets come from the installer's Secret by reference; the chart renders no Secret and no value.
[ "$(yq -N 'select(.kind == "Secret")' <<<"$on")" = "" ] || fail "OIDC render holds a Secret"
refs="$(yq -N 'select(.kind == "Deployment" and .metadata.name == "x-kubemoot-dashboard-oidc") | .spec.template.spec.containers[0].env[] | .name + "=" + .valueFrom.secretKeyRef.name + "/" + .valueFrom.secretKeyRef.key' <<<"$on" | sort | tr '\n' ' ')"
[ "$refs" = "OAUTH2_PROXY_CLIENT_SECRET=dash-oidc/client-secret OAUTH2_PROXY_COOKIE_SECRET=dash-oidc/cookie-secret " ] || fail "the proxy secrets are not read from the installer's Secret: $refs"
if grep -qiE -- '--(client|cookie)-secret' <<<"$on"; then fail "a proxy secret is passed as an argument"; fi
# A long release name keeps every proxy name and label value within 63 characters.
long="$(helm template x "$dash" "${oidc_set[@]}" --set fullnameOverride=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa)"
too_long="$(yq -N 'select(.kind == "Service" or .kind == "Deployment") | (.metadata.name, .spec.selector.matchLabels["app.kubernetes.io/name"], .spec.selector["app.kubernetes.io/name"], .spec.template.metadata.labels["app.kubernetes.io/name"]) | select(. != null and length > 63)' <<<"$long")"
[ -z "$too_long" ] || fail "a proxy name or label value is over 63 characters: $too_long"
# Required settings are refused when missing, and the secret is never optional.
for missing in issuerUrl clientId redirectUrl existingSecret; do
  if helm template x "$dash" "${oidc_set[@]}" --set "auth.oidc.$missing=" >/dev/null 2>&1; then fail "auth.oidc without $missing was accepted"; fi
done
# The proxy answers under the route's prefix, and the dashboard's own RBAC is unchanged by it.
grep -q -- '--proxy-prefix=/dashboard/oauth2"' <<<"$on" || fail "the proxy prefix does not follow the gateway path prefix"
[ "$(helm template x "$dash" "${oidc_set[@]}" --set gateway.pathPrefix=/ | grep -c -- '--proxy-prefix=/oauth2"$')" = "1" ] || fail "the proxy prefix for a root route is wrong"
oidc_rules="$(yq -N 'select(.kind == "ClusterRole") | .rules[] | (.apiGroups | join(",")) + "/" + (.resources | join(",")) + ":" + (.verbs | join(","))' <<<"$(helm template x "$dash" "${oidc_set[@]}" --set global.mode=production --set rbac.crewNamespaceDiscovery=true)")"
[ "$oidc_rules" = "$(printf '%s\n%s' "$TOKEN_REVIEW_RULE" 'kubemoot.ai/crews:list')" ] || fail "OIDC changed the dashboard ServiceAccount rights: $oidc_rules"
# The trusted proxy alone (your own proxy) turns the dashboard switch on and lists its addresses, and renders no proxy.
own="$(helm template x "$dash" --set auth.trustedProxy.enabled=true --set 'auth.trustedProxy.addresses={10.0.0.1,10.0.0.2}')"
[ "$(env_of "$own" KUBEMOOT_DASHBOARD_TRUSTED_PROXY_ADDRESSES)" = "10.0.0.1,10.0.0.2" ] || fail "auth.trustedProxy.addresses did not reach the Deployment"
if grep -q 'oauth2-proxy' <<<"$own"; then fail "auth.trustedProxy alone rendered the proxy"; fi
# The operator chart passes the same values through to its dashboard.
sub="$(render kubemoot-operator --set dashboard.enabled=true --set dashboard.auth.oidc.enabled=true --set dashboard.auth.oidc.issuerUrl=https://idp.example.test \
  --set dashboard.auth.oidc.clientId=kubemoot --set dashboard.auth.oidc.redirectUrl=https://dash.example.test/oauth2/callback --set dashboard.auth.oidc.existingSecret=dash-oidc)"
[ "$(yq -N 'select(.kind == "NetworkPolicy" and .metadata.name == "*only-oidc-proxy") | .kind' <<<"$sub")" = "NetworkPolicy" ] || fail "the operator chart's dashboard renders no proxy policy"

# Standalone chart keeps its own defaults.
standalone="$(helm template x "$here/../../dashboard/charts/kubemoot-dashboard")"
grep -q 'image: ghcr.io/kubemoot/dashboard:' <<<"$standalone" || fail "standalone dashboard image changed"
# The image is a Paketo build: it runs as the run image's user cnb, 1002:1001, and the chart
# keeps the pod non-root with a read-only root file system, no privilege escalation and no
# capabilities.
sc="$(yq -N 'select(.kind == "Deployment") | .spec.template.spec.containers[] | select(.name == "dashboard") | .securityContext | [.runAsUser, .runAsGroup, .runAsNonRoot, .readOnlyRootFilesystem, .allowPrivilegeEscalation, (.capabilities.drop | join(","))] | join(" ")' <<<"$standalone" | grep .)"
[ "$sc" = "1002 1001 true true false ALL" ] || fail "the dashboard container security context is [$sc], want [1002 1001 true true false ALL]"
# The server needs no command or args: the image's launcher starts it.
[ "$(yq -N 'select(.kind == "Deployment") | .spec.template.spec.containers[] | select(.name == "dashboard") | (.command // "none")' <<<"$standalone" | grep .)" = none ] \
  || fail "the dashboard container sets a command; the image entrypoint must start it"
# The root file system is read-only, so the chart gives the server a writable /tmp.
tmp_mount="$(yq -N 'select(.kind == "Deployment") | .spec.template.spec.containers[] | select(.name == "dashboard") | .volumeMounts[] | select(.mountPath == "/tmp") | .name' <<<"$standalone" | grep .)"
[ -n "$tmp_mount" ] || fail "the dashboard container mounts nothing writable at /tmp"
[ "$(yq -N "select(.kind == \"Deployment\") | .spec.template.spec.volumes[] | select(.name == \"${tmp_mount}\") | has(\"emptyDir\")" <<<"$standalone" | grep .)" = true ] \
  || fail "the dashboard /tmp volume is not an emptyDir"
# The dashboard reads the bus as the observer of the cluster account: the operator chart gives it
# the nats.k.observer credential and the observer's reply prefix, and lets it list Crews to find the
# namespaces (the bus names none). It mounts no other NATS credential.
dash_chart="$here/../../dashboard/charts/kubemoot-dashboard"
observer="$(render kubemoot-operator --set dashboard.enabled=true)"
dash_dep() { yq -N 'select(.kind == "Deployment" and .metadata.name == "kubemoot-operator-dashboard")' <<<"$observer"; }
# The operator chart renders other Deployments (the placement service dials NATS too), so read the dashboard's own.
dash_env() { dash_dep | yq -N ".spec.template.spec.containers[0].env[] | select(.name == \"$1\") | .value"; }
[ "$(dash_env NATS_CREDS_FILE)" = /etc/kubemoot/nats-conn/auth/nats.creds ] || fail "the dashboard has no creds file by default"
[ "$(dash_env NATS_INBOX_PREFIX)" = _INBOX.cluster.observer ] || fail "the dashboard's reply prefix is not the observer's"
[ "$(dash_dep | yq -N '.spec.template.spec.volumes[] | select(.name == "nats-conn-auth") | .secret.secretName')" = nats.k.observer ] || fail "the dashboard does not mount the nats.k.observer Secret"
[ "$(dash_dep | yq -N '.spec.template.spec.volumes[] | select(.name == "nats-conn-auth") | .secret.items[0].key')" = nats.creds ] || fail "the dashboard does not read the key nats.creds"
[ "$(dash_env KUBEMOOT_DASHBOARD_CREW_NAMESPACE_DISCOVERY)" = true ] || fail "the operator chart does not let the dashboard find the namespaces that hold crews"
for name in NATS_USER NATS_PASSWORD NATS_TOKEN; do
  [ -z "$(dash_dep | yq -N ".spec.template.spec.containers[0].env[] | select(.name == \"$name\") | .name")" ] || fail "the dashboard sets $name next to its creds file"
done
# The standalone chart stays anonymous by default, takes a reply prefix with a creds file, and
# refuses the prefix without one (it is only the creds user's).
standalone_nats="$(helm template x "$dash_chart")"
[ -z "$(env_of "$standalone_nats" NATS_INBOX_PREFIX)" ] || fail "the standalone dashboard sets a reply prefix by default"
with_creds="$(helm template x "$dash_chart" --set nats.auth.secret=c --set nats.auth.credsKey=nats.creds --set nats.auth.inboxPrefix=_INBOX.x.y)"
[ "$(env_of "$with_creds" NATS_INBOX_PREFIX)" = _INBOX.x.y ] || fail "nats.auth.inboxPrefix did not reach the Deployment"
helm template x "$dash_chart" --set nats.auth.secret=c --set nats.auth.userKey=u --set nats.auth.passwordKey=p >/dev/null 2>&1 && fail "a user and password were accepted: only a creds file is"
helm template x "$dash_chart" --set nats.auth.credsKey=nats.creds >/dev/null 2>&1 && fail "nats.auth keys without a secret were accepted"
echo "dashboard subchart tests: PASS"
