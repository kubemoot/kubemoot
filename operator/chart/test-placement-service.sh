#!/usr/bin/env bash
# Render tests for the placement service: every install renders it (a ServiceAccount, a
# two-replica Deployment, a Service and a PodDisruptionBudget), a Role that lets it patch its own Pod's
# role label, and every agent is pointed at it. No value turns either off: a values file from before the
# switches were removed (placementService.enabled, placementService.agentsUse) changes nothing.
# Needs helm and yq. Run from anywhere: operator/chart/test-placement-service.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
render() { helm template kubemoot-operator "$chart" --namespace kubemoot "$@"; }
name=kubemoot-operator-placement-service
pick() { yq -N "select(.kind == \"$1\" and .metadata.name == \"$name\") | $2" <<<"$3"; }

# Rendered by default, and KubemootConfig points every agent at it.
out="$(render)"
[ "$(pick ServiceAccount .automountServiceAccountToken "$out")" = true ] || fail "ServiceAccount has no API token for the role label"
[ "$(pick Deployment .spec.replicas "$out")" = 2 ] || fail "replicas is not 2"
[ "$(pick Deployment .spec.template.spec.automountServiceAccountToken "$out")" = true ] || fail "pod has no API token for the role label"
[ "$(pick Deployment .spec.template.spec.serviceAccountName "$out")" = "$name" ] || fail "wrong serviceAccountName"
[ "$(pick Deployment .spec.strategy.rollingUpdate.maxUnavailable "$out")" = 1 ] || fail "rollout maxUnavailable is not 1"
c='.spec.template.spec.containers[0]'
[ "$(pick Deployment "$c.image" "$out")" = "ghcr.io/kubemoot/placement-service:0.0.0" ] || fail "image ignores the global registry or tag"
[ "$(pick Deployment "$c.securityContext.readOnlyRootFilesystem" "$out")" = true ] || fail "root filesystem is writable"
[ "$(pick Deployment "$c.securityContext.capabilities.drop[0]" "$out")" = ALL ] || fail "capabilities not dropped"
[ "$(pick Deployment ".spec.template.spec.securityContext.seccompProfile.type" "$out")" = RuntimeDefault ] || fail "no seccomp profile"
[ "$(pick Deployment "$c.readinessProbe.httpGet.path" "$out")" = /q/health/ready ] || fail "readiness path"
[ "$(pick Deployment "$c.livenessProbe.httpGet.path" "$out")" = /q/health/live ] || fail "liveness path"
[ "$(pick Deployment "$c.env[] | select(.name == \"NATS_URL\") | .value" "$out")" = "nats://nats.nats.svc.cluster.local:4222" ] || fail "NATS_URL"
[ "$(pick Deployment "$c.env[] | select(.name == \"KUBEMOOT_PLACEMENT_LEASE_SECONDS\") | .value" "$out")" = 15 ] || fail "lease seconds"
[ "$(pick Deployment "$c.env[] | select(.name == \"KUBEMOOT_PLACEMENT_TICKET_TTL_SECONDS\") | .value" "$out")" = 600 ] || fail "ticket ttl"
[ "$(pick Deployment "$c.env[] | select(.name == \"HOSTNAME\") | .valueFrom.fieldRef.fieldPath" "$out")" = metadata.name ] || fail "HOSTNAME is not the pod name"
[ "$(pick Deployment "$c.env[] | select(.name == \"NATS_USER\") | .name" "$out")" = "" ] || fail "NATS_USER set without a secret"
[ "$(pick Service .spec.type "$out")" = ClusterIP ] || fail "Service is not ClusterIP"
[ "$(pick Service .spec.ports[0].port "$out")" = 8080 ] || fail "Service port"
[ "$(pick Service .spec.ports[0].name "$out")" = http ] || fail "Service port name"
[ "$(pick PodDisruptionBudget .spec.maxUnavailable "$out")" = 1 ] || fail "PDB maxUnavailable is not 1"
[ "$(pick PodDisruptionBudget .spec.minAvailable "$out")" = null ] || fail "PDB sets minAvailable"
# Readiness is not leadership: the route to the leader is the role label. Every replica is Ready, so Helm and
# Flux waits finish; the Service selects the leader by the label the leader puts on its own Pod.
[ "$(pick Service '.spec.selector."kubemoot.ai/placement-role"' "$out")" = leader ] || fail "the Service does not select the leader by the role label"
[ "$(pick Deployment '.spec.template.metadata.labels."kubemoot.ai/placement-role"' "$out")" = null ] || fail "the pod template carries the role label, so every replica would be routed to"
[ "$(pick Deployment '.spec.selector.matchLabels."kubemoot.ai/placement-role"' "$out")" = null ] || fail "the Deployment selector includes the role label"
[ "$(pick Deployment "$c.env[] | select(.name == \"POD_NAME\") | .valueFrom.fieldRef.fieldPath" "$out")" = metadata.name ] || fail "POD_NAME is not the pod name"
[ "$(pick Deployment "$c.env[] | select(.name == \"POD_NAMESPACE\") | .valueFrom.fieldRef.fieldPath" "$out")" = metadata.namespace ] || fail "POD_NAMESPACE"
[ "$(pick Deployment "$c.readinessProbe.httpGet.path" "$out")" != /q/health/group/placement-role ] || fail "readiness reads the role group"
# The Role is namespaced, grants get, list and patch on pods and nothing else, and is bound to the service's ServiceAccount.
[ "$(pick Role '.rules | length' "$out")" = 1 ] || fail "the Role has more than one rule"
[ "$(pick Role '.rules[0].verbs | join(",")' "$out")" = "get,list,patch" ] || fail "the Role grants more than get, list and patch"
[ "$(pick Role '.rules[0].resources | join(",")' "$out")" = pods ] || fail "the Role covers more than pods"
[ "$(pick Role .rules[0].apiGroups[0] "$out")" = "" ] || fail "the Role is not on the core API group"
[ "$(pick Role .metadata.namespace "$out")" = kubemoot ] || fail "the Role is not in the release namespace"
[ "$(pick RoleBinding .subjects[0].name "$out")" = "$name" ] || fail "the RoleBinding does not bind the service's ServiceAccount"
[ "$(pick RoleBinding .roleRef.kind "$out")" = Role ] || fail "the binding is not to a Role"
# Where the cluster has ValidatingAdmissionPolicy, admission narrows the Role: only the placement service's ServiceAccount
# is matched, only placement service Pods may be updated, and only the role label may change. Without the API the chart renders without it.
[ -z "$(yq -N 'select(.kind == "ValidatingAdmissionPolicy") | .kind' <<<"$out")" ] || fail "the policy rendered without the API on the cluster"
vapout="$(render --api-versions admissionregistration.k8s.io/v1/ValidatingAdmissionPolicy)"
vp() { yq -N "select(.kind == \"ValidatingAdmissionPolicy\" and .metadata.name == \"$name-role-label\") | $1" <<<"$vapout"; }
[ "$(vp .spec.matchConditions[0].expression)" = "request.userInfo.username == \"system:serviceaccount:kubemoot:$name\"" ] || fail "the policy does not match only the placement service's ServiceAccount"
[ "$(vp '.spec.matchConstraints.resourceRules[0].operations | join(",")')" = UPDATE ] || fail "the policy does not match Pod updates only"
[ "$(vp '.spec.validations | length')" = 4 ] || fail "the policy does not hold its four checks"
for needle in "app.kubernetes.io/component'] == 'placement-service'" "kubemoot.ai/placement-role" "== 'leader'" "object.spec == oldObject.spec"; do
  grep -qF -- "$needle" <<<"$(vp '.spec.validations[].expression')" || fail "the policy lacks a check on: $needle"
done
[ "$(yq -N "select(.kind == \"ValidatingAdmissionPolicyBinding\" and .metadata.name == \"$name-role-label\") | .spec.policyName" <<<"$vapout")" = "$name-role-label" ] || fail "the binding names the wrong policy"
[ "$(yq -N "select(.kind == \"ValidatingAdmissionPolicyBinding\" and .metadata.name == \"$name-role-label\") | .spec.validationActions[0]" <<<"$vapout")" = Deny ] || fail "the binding does not deny"
[ -z "$(yq -N "select((.kind == \"ClusterRole\" or .kind == \"ClusterRoleBinding\") and .metadata.name == \"$name\") | .kind" <<<"$out")" ] \
  || fail "cluster-wide RBAC rendered for the placement service"
[ "$(yq -N 'select(.kind == "KubemootConfig") | .spec.defaults.scheduler.placementService.enabled' <<<"$out")" = true ] || fail "agents are not pointed at the placement service"
[ "$(yq -N 'select(.kind == "KubemootConfig") | .spec.defaults.scheduler.placementService.url' <<<"$out")" = "http://$name.kubemoot.svc:8080" ] || fail "default URL"

# The placement URL override reaches the KubemootConfig.
out="$(render --set placementService.url=http://example:9)"
[ "$(yq -N 'select(.kind == "KubemootConfig") | .spec.defaults.scheduler.placementService.url' <<<"$out")" = "http://example:9" ] || fail "url override"

# A custom replica count.
out="$(render --set placementService.replicaCount=3)"
[ "$(pick Deployment .spec.replicas "$out")" = 3 ] || fail "replicaCount ignored"

# There is no off switch. The two values keys the chart once had are gone, and a values file that
# still sets them changes nothing: the service is rendered and agents still use it.
values="$here/kubemoot-operator/values.yaml"
for key in enabled agentsUse; do
  [ "$(yq ".placementService | has(\"$key\")" "$values")" = false ] || fail "placementService.$key is a chart value again"
done
out="$(render --set placementService.enabled=false --set placementService.agentsUse=false)"
[ "$(pick Deployment .spec.replicas "$out")" = 2 ] || fail "placementService.enabled=false removed the Deployment"
[ "$(pick Service .spec.ports[0].port "$out")" = 8080 ] || fail "placementService.enabled=false removed the Service"
[ "$(yq -N 'select(.kind == "KubemootConfig") | .spec.defaults.scheduler.placementService.enabled' <<<"$out")" = true ] \
  || fail "placementService.agentsUse=false stopped agents using the service"
# The operator's own copy of the address stays the in-cluster Service.
[ "$(yq -N 'select(.kind == "Deployment") | .spec.template.spec.containers[0].env[] | select(.name == "PLACEMENT_SERVICE_URL") | .value' <<<"$out")" = "http://$name.kubemoot.svc:8080" ] \
  || fail "the operator is not given the placement service address"

# kubemootConfig.create=false leaves agents no placement URL from the chart, so the render fails with a message
# that names the fix, unless the chart is given the address.
msg="$(render --set kubemootConfig.create=false 2>&1 || true)"
case "$msg" in *"set placementService.url"*) ;; *) fail "create=false without placementService.url did not fail the render with a clear message: $msg" ;; esac
out="$(render --set kubemootConfig.create=false --set placementService.url=http://own:8080)"
[ "$(yq -N 'select(.kind == "KubemootConfig") | .kind' <<<"$out")" = "" ] || fail "a KubemootConfig is rendered with create=false"
[ "$(pick Deployment .spec.replicas "$out")" = 2 ] || fail "the placement service is not rendered with create=false"

# Scheduler settings a user gives the KubemootConfig do not displace the placement service.
out="$(render --set kubemootConfig.defaults.scheduler.strategy=bin-pack)"
[ "$(yq -N 'select(.kind == "KubemootConfig") | .spec.defaults.scheduler.placementService.enabled' <<<"$out")" = true ] || fail "scheduler settings dropped the placement service"

# The leader bucket's TTL follows placementService.leaseSeconds: the operator creates the bucket and is told.
out="$(helm template t "$chart" --show-only templates/deployment.yaml --set placementService.leaseSeconds=30)"
[ "$(yq -N '.spec.template.spec.containers[0].env[] | select(.name == "KUBEMOOT_PLACEMENT_LEASE_SECONDS") | .value' <<<"$out")" = 30 ] || fail "the operator is not told the leader bucket TTL"

# A private mirror prefixes the image like every other Kubemoot image.
out="$(render --set global.imageRegistry=harbor.example/kubemoot)"
[ "$(pick Deployment "$c.image" "$out")" = "harbor.example/kubemoot/placement-service:0.0.0" ] || fail "image ignores global.imageRegistry"

# The scheduler settings of the existing KubemootConfig are kept.
out="$(render --set kubemootConfig.defaults.scheduler.enabled=true)"
[ "$(yq -N 'select(.kind == "KubemootConfig") | .spec.defaults.scheduler.enabled' <<<"$out")" = true ] || fail "scheduler settings lost"

echo "all placement service render tests passed"
