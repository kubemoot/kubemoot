#!/usr/bin/env bash
# Render tests for the NATS connection (nats.tls, nats.bus and the per-component credentials):
# TLS off by default; a CA bundle and a client certificate reach the operator and the placement
# service; the operator is told which Secrets to hand on and the sizes of what each namespace and crew
# may hold; the placement service and the accelerator MCP server mount the credential the operator makes
# for them; no component takes a global credential; the bootstrap Job is gone. Needs helm and yq.
# Run from anywhere: operator/chart/test-nats-connection.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
render() { helm template kubemoot-operator "$chart" --namespace kubemoot --set placementService.enabled=true "$@"; }
op=kubemoot-operator
ps=kubemoot-operator-placement-service
op_env() { yq -N "select(.kind == \"Deployment\" and .metadata.name == \"$op\") | .spec.template.spec.containers[0].env[] | select(.name == \"$1\") | .value" <<<"$2"; }

# Off by default: no TLS variables and no TLS volumes on the operator.
out="$(render)"
if grep -qE 'name: (nats-conn-ca|nats-conn-client|NATS_CA_FILE|KUBEMOOT_NATS_CA)' <<<"$out"; then fail "TLS options rendered by default"; fi

# The bootstrap Job is gone: the operator creates every stream and bucket.
[ -z "$(yq -N 'select(.kind == "Job") | .metadata.name' <<<"$out" | grep -i nats || true)" ] || fail "a NATS bootstrap Job is rendered"

# The sizes reach the operator, from the chart values.
[ "$(op_env KUBEMOOT_BUS_DEFAULT_STORAGE_CAP "$out")" = 4GiB ] || fail "default storage cap"
[ "$(op_env KUBEMOOT_BUS_DISCUSS_MAX_BYTES "$out")" = 128MiB ] || fail "discuss max bytes"
[ "$(op_env KUBEMOOT_BUS_WORKSPACE_MAX_BYTES "$out")" = 128MiB ] || fail "workspace max bytes"
out="$(render --set nats.bus.defaultStorageCap=8GiB --set nats.streams.discuss.maxMessages=9000 --set nats.stores.fitnessArtifacts.maxAge=48h)"
[ "$(op_env KUBEMOOT_BUS_DEFAULT_STORAGE_CAP "$out")" = 8GiB ] || fail "storage cap value"
[ "$(op_env KUBEMOOT_BUS_DISCUSS_MAX_MESSAGES "$out")" = 9000 ] || fail "discuss max messages"
[ "$(op_env KUBEMOOT_BUS_FITNESS_MAX_AGE "$out")" = 48h ] || fail "fitness max age"

# CA bundle and client certificate.
out="$(render --set nats.url=tls://nats:4222 --set nats.tls.caSecret=nats-ca --set nats.tls.caKey=bundle.pem --set nats.tls.clientSecret=nats-client)"
[ "$(op_env NATS_CA_FILE "$out")" = /etc/kubemoot/nats-conn/ca/ca.crt ] || fail "operator CA file"
[ "$(op_env NATS_CLIENT_KEY_FILE "$out")" = /etc/kubemoot/nats-conn/client/tls.key ] || fail "operator client key file"
[ "$(op_env KUBEMOOT_NATS_CA_KEY "$out")" = bundle.pem ] || fail "operator is not told the CA key"
[ "$(yq -N 'select(.kind == "Deployment" and .metadata.name == "'$op'") | .spec.template.spec.volumes[] | select(.name == "nats-conn-ca") | .secret.items[0].key' <<<"$out")" = bundle.pem ] || fail "CA volume key"
[ "$(yq -N 'select(.kind == "Deployment" and .metadata.name == "'$ps'") | .spec.template.spec.volumes[] | select(.name == "nats-conn-client") | .secret.secretName' <<<"$out")" = nats-client ] || fail "placement service client certificate volume"

# The operator holds no credential Secret: it signs its own. The placement service mounts the user
# the operator made for it, with its own reply prefix.
out="$(render)"
if [ -n "$(op_env NATS_CREDS_FILE "$out")" ]; then fail "the operator was given a credential"; fi
[ "$(yq -N 'select(.kind == "Deployment" and .metadata.name == "'$ps'") | .spec.template.spec.volumes[] | select(.name == "nats-conn-auth") | .secret.secretName' <<<"$out")" = nats.k.placement ] || fail "placement credential Secret"
[ "$(yq -N 'select(.kind == "Deployment" and .metadata.name == "'$ps'") | .spec.template.spec.containers[0].env[] | select(.name == "NATS_INBOX_PREFIX") | .value' <<<"$out")" = _INBOX.cluster.placement ] || fail "placement inbox prefix"
[ "$(yq -N 'select(.kind == "Deployment" and .metadata.name == "'$ps'") | .spec.template.spec.containers[0].env[] | select(.name == "NATS_CREDS_FILE") | .value' <<<"$out")" = /etc/kubemoot/nats-conn/auth/nats.creds ] || fail "placement creds file"

# No global credential any more: the values are refused as unknown by being ignored, so they must not
# reach any workload.
out="$(render --set nats.auth.secret=old --set nats.auth.userKey=u --set nats.auth.passwordKey=p)"
if grep -qE 'name: (NATS_USER|NATS_PASSWORD|NATS_TOKEN)|KUBEMOOT_NATS_AUTH' <<<"$out"; then fail "a global credential reached a workload"; fi

# The accelerator MCP server asks for its cluster profile.
out="$(render --set acceleratorMcp.enabled=true)"
[ "$(yq -N 'select(.kind == "MCPServer" and .metadata.name == "accelerator-mcp") | .metadata.annotations["kubemoot.ai/nats-connection"]' <<<"$out")" = accelerator ] || fail "accelerator-mcp does not ask for its NATS profile"
echo "PASS: nats connection"
