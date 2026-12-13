#!/usr/bin/env bash
# Shared by the kind tests (identity, isolation). Sourced, never run.

# install_nats_operator_mode ROOT OPERATOR_BINARY WORKDIR: the trust the operator signs with
# ("bus-init", made before the server starts) and the upstream NATS chart in operator mode with the
# full resolver, as the quickstart installs it. Without the trust Secret the operator cannot sign a
# namespace's account and no Moot or crew gets a NATS credential.
install_nats_operator_mode() {
  local root="$1" operator="$2" work="$3"
  kubectl create namespace kubemoot --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  "$operator" bus-init --namespace kubemoot >"$work/bus-init.out"
  python3 - "$work/bus-init.out" "$work/trust-secret.yaml" "$work/trust-values.yaml" <<'PY'
import sys
secret, _, values = open(sys.argv[1]).read().partition("# ---- nats-values ----")
open(sys.argv[2], "w").write(secret)
open(sys.argv[3], "w").write(values)
PY
  kubectl apply -f "$work/trust-secret.yaml" >/dev/null
  local chart
  chart="$("$root/quickstart/fetch-chart.sh" nats https://nats-io.github.io/k8s/helm/charts/ nats "$work/nats-chart" "$(yq '.dependencies[] | select(.name == "nats") | .version' "$root/quickstart/nats-chart/Chart.yaml")")"
  helm upgrade --install nats "$chart" --namespace nats --create-namespace \
    --values "$root/quickstart/nats-values.yaml" --values "$work/trust-values.yaml" --wait --timeout 10m >/dev/null
}
