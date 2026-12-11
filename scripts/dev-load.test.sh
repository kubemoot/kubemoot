#!/usr/bin/env bash
# Tests for dev-load.sh with fake ko, kind, kubectl and docker on PATH; nothing touches a
# cluster or builds an image. Run: bash scripts/dev-load.test.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
script="$here/dev-load.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0

check() {
  local name="$1" want="$2" got="$3"
  if [ "$want" = "$got" ]; then echo "ok   $name"; else
    echo "FAIL $name: want [$want] got [$got]"; failures=$((failures + 1)); fi
}
contains() {
  local name="$1" needle="$2" hay="$3"
  if grep -qF -- "$needle" <<<"$hay"; then echo "ok   $name"; else
    echo "FAIL $name: [$needle] not in:"; printf '       %s\n' "${hay//$'\n'/$'\n       '}"; failures=$((failures + 1)); fi
}

# The fakes log every call to $FAKE/log. Edit the cluster with plain files in $FAKE:
#   server (default https://127.0.0.1:40000)   nodes (default kubemoot-control-plane)
#   rollout_fails (exists: rollout status fails)
fakes() {
  FAKE="$work/fake.$1"; export FAKE
  rm -rf "${FAKE:?}" "${work:?}/bin"; mkdir -p "$FAKE" "$work/bin"
  : >"$FAKE/log"
  cat >"$work/bin/ko" <<'STUB'
#!/usr/bin/env bash
echo "ko $* (cwd=${PWD##*/} KO_DOCKER_REPO=${KO_DOCKER_REPO:-} KO_DEFAULTBASEIMAGE=${KO_DEFAULTBASEIMAGE:-})" >>"$FAKE/log"
STUB
  cat >"$work/bin/docker" <<'STUB'
#!/usr/bin/env bash
echo "docker $*" >>"$FAKE/log"
STUB
  cat >"$work/bin/kind" <<'STUB'
#!/usr/bin/env bash
echo "kind $*" >>"$FAKE/log"
if [ "$1 $2" = "get kubeconfig" ]; then
  echo "kubeconfig-file"; exit 0
fi
STUB
  cat >"$work/bin/kubectl" <<'STUB'
#!/usr/bin/env bash
echo "kubectl $*" >>"$FAKE/log"
# Every call must use the temp kubeconfig, never the user's.
echo "${KUBECONFIG:-unset}" >>"$FAKE/kubeconfigs"
case "$*" in
  *"config view"*) cat "$FAKE/server" 2>/dev/null || echo https://127.0.0.1:40000 ;;
  *"get nodes"*) cat "$FAKE/nodes" 2>/dev/null || echo kubemoot-control-plane ;;
  *"rollout status"*) [ ! -e "$FAKE/rollout_fails" ] || { echo "error: timed out waiting" >&2; exit 1; } ;;
  *"get events"*)
    echo "LAST SEEN   TYPE      REASON    OBJECT                              MESSAGE"
    echo "3s          Warning   Failed    pod/kubemoot-operator-abc           ErrImageNeverPull" ;;
  *"get pods"*) printf 'pod/kubemoot-operator-old\npod/kubemoot-operator-abc\n' ;;
  *logs*) echo "log line from the container" ;;
esac
STUB
  chmod +x "$work/bin/"*
  export PATH="$work/bin:$PATH"
}

# run ARGS...: output (stdout and stderr) and status, in $out and $rc.
run() { set +e; out="$(bash "$script" "$@" 2>&1)"; rc=$?; set -e; }
log() { cat "$FAKE/log"; }

# An unknown component is refused and the known ones are listed.
fakes unknown
run nonsense
check "an unknown component exits 2" 2 "$rc"
contains "an unknown component names itself" "unknown component: nonsense" "$out"
contains "an unknown component lists the known ones" "operator crew-liaison" "$out"
check "an unknown component runs nothing" "" "$(log)"

# A Java component is refused with the CI path named.
fakes java
run agent-runtime
check "a Java component exits 2" 2 "$rc"
contains "a Java component points at the CI path" "Java native image; use the CI path" "$out"
check "a Java component runs nothing" "" "$(log)"
run placement-service
contains "placement-service is refused as Java" "Java native image" "$out"

# A component the operator creates is refused with a reason.
run discussion-gateway
check "an operator-created component exits 2" 2 "$rc"
contains "an operator-created component says why" "created per crew by the operator" "$out"

# No arguments: usage.
run
check "no component exits 2" 2 "$rc"

# ko missing: the pinned install hint.
fakes noko
rm "$work/bin/ko"
run_noko() { set +e; out="$(PATH="$work/bin:/usr/bin:/bin" bash "$script" operator 2>&1)"; rc=$?; set -e; }
if ! PATH="$work/bin:/usr/bin:/bin" command -v ko >/dev/null 2>&1; then
  run_noko
  check "a missing ko exits 2" 2 "$rc"
  contains "a missing ko prints the pinned install hint" "go install github.com/google/ko@v" "$out"
fi

# The operator: ko, kind load and set image built correctly.
fakes operator
run operator
check "the operator run succeeds" 0 "$rc"
tag="$(git -C "$here/.." rev-parse --short=8 HEAD)"
l="$(log)"
contains "ko builds in the operator module" "ko build --bare --local --tags " "$l"
contains "ko builds the cmd package there" "./cmd (cwd=operator KO_DOCKER_REPO=ko.local/kubemoot-operator " "$l"
contains "ko uses the distroless static base" "KO_DEFAULTBASEIMAGE=gcr.io/distroless/static:nonroot" "$l"
contains "the tag is the short sha plus -dev" "${tag}" "$l"
image="$(sed -n 's/^kind load docker-image \([^ ]*\) --name.*/\1/p' "$FAKE/log")"
contains "the image tag ends in -dev" "-dev" "$image"
contains "the image is under ko.local" "ko.local/kubemoot-operator:${tag}" "$image"
contains "kind load names the cluster" "kind load docker-image ${image} --name kubemoot" "$l"
contains "set image names the deployment and container" "kubectl -n kubemoot set image deployment/kubemoot-operator manager=${image}" "$l"
contains "the pull policy is IfNotPresent" "IfNotPresent" "$l"
contains "the rollout is waited on with the default timeout" "rollout status deployment/kubemoot-operator --timeout=3m" "$l"
contains "the last line names component, image and result" "dev-load: operator ${image} rollout ok" "$(tail -n 1 <<<"$out")"

# The crew liaison, with a cluster name, namespace and timeout.
fakes liaison
printf 'dl-control-plane dl-worker\n' >"$FAKE/nodes"
run crew-liaison --kind-name dl --namespace km --timeout 90s
check "the liaison run succeeds" 0 "$rc"
l="$(log)"
contains "ko builds the liaison from its module root" "ko build --bare --local --tags " "$l"
contains "the liaison package is the module root" ". (cwd=crew-liaison KO_DOCKER_REPO=ko.local/kubemoot-crew-liaison " "$l"
contains "kind load uses --kind-name" "--name dl" "$l"
contains "kind get kubeconfig uses --kind-name" "kind get kubeconfig --name dl" "$l"
contains "set image names the liaison container" "kubectl -n km set image deployment/kubemoot-operator-liaison crew-liaison=ko.local/kubemoot-crew-liaison:" "$l"
contains "--timeout is passed on" "rollout status deployment/kubemoot-operator-liaison --timeout=90s" "$l"

# Every kubectl call used a temp kubeconfig that is gone afterwards, and the user's is untouched.
paths="$(sort -u "$FAKE/kubeconfigs")"
check "kubectl used one kubeconfig" 1 "$(wc -l <<<"$paths" | tr -d ' ')"
contains "the kubeconfig is a dev-load temp file" "dev-load-kubeconfig." "$paths"
if [ -e "$paths" ]; then echo "FAIL the temp kubeconfig was not removed: $paths"; failures=$((failures + 1)); else echo "ok   the temp kubeconfig is removed on exit"; fi

# The temp file is private and removed even when the run fails.
fakes cleanup
printf 'https://10.0.0.5:6443\n' >"$FAKE/server"
run operator
paths="$(sort -u "$FAKE/kubeconfigs")"
if [ -e "$paths" ]; then echo "FAIL the temp kubeconfig survived a refusal: $paths"; failures=$((failures + 1)); else echo "ok   the temp kubeconfig is removed after a refusal"; fi

# A non-kind context: a remote server address.
check "a remote server exits 2" 2 "$rc"
contains "a remote server is named in the refusal" "refusing: the API server is https://10.0.0.5:6443" "$out"
check "a remote server builds and changes nothing" "" "$(grep -E '^(ko|kind load|kubectl .*(set image|patch|rollout))' "$FAKE/log" || true)"

# A non-kind context: local server but no control-plane node of that name.
fakes nonkind
printf 'gke-pool-1\n' >"$FAKE/nodes"
run operator
check "a non-kind node exits 2" 2 "$rc"
contains "a non-kind node is named in the refusal" "no node named kubemoot-control-plane (nodes: gke-pool-1)" "$out"
check "a non-kind node builds and changes nothing" "" "$(grep -E '^(ko|kind load|kubectl .*(set image|patch|rollout))' "$FAKE/log" || true)"

# A rollout failure prints events and a log tail and exits 1.
fakes rollout
: >"$FAKE/rollout_fails"
run operator
check "a rollout failure exits 1" 1 "$rc"
contains "a rollout failure prints events" "ErrImageNeverPull" "$out"
contains "a rollout failure prints a log tail" "log line from the container" "$out"
contains "a rollout failure asks for the container's logs" "logs pod/kubemoot-operator-abc -c manager --tail=30" "$(log)"
contains "the last line reports the failure" "rollout failed" "$(tail -n 1 <<<"$out")"

if [ "$failures" -gt 0 ]; then echo "$failures failed"; exit 1; fi
echo "all passed"
