#!/usr/bin/env bash
# shellcheck disable=SC2154  # work, ROOT, CLUSTER and IMAGE_TAG are the caller's
# Shared by the kind tests (identity, isolation, dashboard-browser). Sourced, never run.
# The caller sets ROOT (the checkout), CLUSTER (the kind cluster), IMAGE_TAG and work (a scratch
# directory), and KIND_TEST (the name its messages start with).

# step TITLE: a heading in the output.
step() { printf '\n== %s ==\n' "$*"; }

# wait_until LABEL SECONDS COMMAND...: poll until COMMAND succeeds. The budget is a safety net; the
# command reads the state being waited for.
wait_until() {
  local label="$1" budget="$2"; shift 2
  local deadline=$(( $(date +%s) + budget ))
  until "$@" >/dev/null 2>&1; do
    [ "$(date +%s)" -lt "$deadline" ] || { echo "${KIND_TEST:-kind-test}: $label not ready after ${budget}s" >&2; return 1; }
    sleep 3
  done
}

# build_go_image NAME MODULE PACKAGE: the static binary of PACKAGE (in the Go module MODULE) in a
# scratch image, tagged ghcr.io/kubemoot/NAME:IMAGE_TAG and loaded into the kind cluster. The binary
# stays at $work/image/app until the next build.
build_go_image() {
  mkdir -p "$work/image"
  cp /etc/ssl/certs/ca-certificates.crt "$work/image/ca-certificates.crt"
  printf 'FROM scratch\nCOPY ca-certificates.crt /etc/ssl/certs/ca-certificates.crt\nCOPY app /app\nUSER 65532:65532\nENTRYPOINT ["/app"]\n' >"$work/image/Dockerfile"
  (cd "$ROOT/$2" && "$ROOT/.github/scripts/go-build-static.sh" "$work/image/app" "$3")
  docker build -q -t "ghcr.io/kubemoot/$1:$IMAGE_TAG" "$work/image" >/dev/null
  kind load docker-image --name "$CLUSTER" "ghcr.io/kubemoot/$1:$IMAGE_TAG" >/dev/null
}

# install_operator VALUES_FILE [HELM_ARGS...]: the operator chart of this checkout, its CRDs applied
# first, the image tag IMAGE_TAG from build_go_image. It waits for the operator and not for helm's
# --wait, which would also wait for the placement service: its image is not loaded and its NATS
# credentials are made only once a crew exists. The tests need the operator.
# retiredCRDs is emptied: its post-install hook Job runs the test-runner image, which exists only at a
# released version (the chart stamps it), and a fresh cluster has no retired CRD to remove.
install_operator() {
  local values="$1"; shift
  local chart="$ROOT/operator/chart/kubemoot-operator"
  helm dependency build "$chart" >/dev/null
  kubectl apply --server-side --force-conflicts -f "$chart/crds" >/dev/null
  helm upgrade --install kubemoot-operator "$chart" --namespace kubemoot --create-namespace \
    --values "$values" --set "nats.bus.defaultStorageCap=2GiB" \
    --set "image.tag=$IMAGE_TAG" --set "image.pullPolicy=IfNotPresent" --set retiredCRDs=null "$@" >/dev/null
  kubectl -n kubemoot rollout status deploy/kubemoot-operator --timeout=300s
}
