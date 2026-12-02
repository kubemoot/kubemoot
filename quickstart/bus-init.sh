#!/usr/bin/env bash
# Runs the operator's "bus-init" in the cluster and prints its output (a Secret manifest, then a line
# "# ---- nats-values ----", then the NATS chart values). The operator image is the one the chart
# installs, so the quickstart needs nothing beyond kubectl and helm.
# Usage: bus-init.sh [--existing]
# With --existing the seeds of the Secret kubemoot-nats-trust are reused (mounted into the pod, never
# written anywhere else), so the values printed again match the trust the operator already holds.
# Environment: KUBEMOOT_CHART, KUBEMOOT_CHART_VERSION, KUBEMOOT_IMAGE_TAG as in quickstart.sh.
set -euo pipefail
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
existing=false; [ "${1:-}" = "--existing" ] && existing=true; args=()

chart="${KUBEMOOT_CHART:-oci://ghcr.io/kubemoot/charts/kubemoot-operator}"
render=(helm template kubemoot-operator "$chart" --namespace kubemoot --values "$HERE/operator-values.yaml" --show-only templates/deployment.yaml)
[ -n "${KUBEMOOT_CHART_VERSION:-}" ] && render+=(--version "$KUBEMOOT_CHART_VERSION")
if [ -n "${KUBEMOOT_IMAGE_TAG:-}" ]; then
  render+=(--set "image.tag=$KUBEMOOT_IMAGE_TAG" --set "image.pullPolicy=IfNotPresent" --set dashboard.enabled=false)
fi
[ -d "$chart" ] && helm dependency build "$chart" >/dev/null
image="$("${render[@]}" | awk '/^ *image: / && !found { gsub(/"/, "", $2); print $2; found = 1 }')"
[ -n "$image" ] || { echo "bus-init: could not find the operator image in the chart" >&2; exit 2; }

pod="bus-init-$RANDOM"
overrides='{"spec":{"containers":[{"name":"'"$pod"'","image":"'"$image"'","imagePullPolicy":"IfNotPresent","args":[]}]}}'
if $existing; then
  # Reuse the seeds of an install that exists: they come from the cluster's Secret, so no seed is
  # written anywhere but this pod's memory-backed volume.
  overrides='{"spec":{"volumes":[{"name":"trust","secret":{"secretName":"kubemoot-nats-trust"}}],"containers":[{"name":"'"$pod"'","image":"'"$image"'","imagePullPolicy":"IfNotPresent",
    "volumeMounts":[{"name":"trust","mountPath":"/trust"}]}]}}'
  args=(--operator-seed-file /trust/operator.nk --system-seed-file /trust/system.nk)
fi
kubectl run "$pod" -n kubemoot --rm -i --quiet --restart=Never --image="$image" --image-pull-policy=IfNotPresent \
  --overrides="$overrides" -- bus-init --namespace kubemoot ${args[@]+"${args[@]}"}
