#!/usr/bin/env bash
# Tests for quickstart-released.sh with helm stubbed.
# Usage: bash .github/scripts/test-quickstart-released.sh   (exit 0 = all passed)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(mktemp -d)"
trap 'rm -rf "$root"' EXIT
mkdir -p "${root}/bin"
cat > "${root}/bin/helm" <<'EOF2'
#!/usr/bin/env bash
echo "helm $*" >> "$LOG"
case "$1" in
  show) echo "version: ${STUB_VERSION:-}" ;;
  template) echo "image: ghcr.io/kubemoot/kubemoot-operator:1.2.3"; echo "image: ghcr.io/kubemoot/agent-runtime:1.2.3"
            echo "image: ghcr.io/kubemoot/discussion-gateway:1.2.3"; echo "image: ghcr.io/kubemoot/placement-service:1.2.3" ;;
esac
EOF2
chmod +x "${root}/bin/helm"
export PATH="${root}/bin:${PATH}" LOG="${root}/calls.log" STUB_VERSION=1.2.3
failures=0
check() {
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi
}
# run MODE VAR=VALUE...: the output of one subcommand, on one line.
run() {
  local mode="$1"; shift
  : > "$LOG"; : > "${root}/out"
  (
    unset REGISTRY CHART_VERSION REHEARSAL SCAFFOLD_DIR VERSION CHART_REF
    export GITHUB_OUTPUT="${root}/out" SCAFFOLD_DIR=.ci/test/quickstart
    for kv in "$@"; do export "${kv?}"; done
    bash "${here}/quickstart-released.sh" "$mode" 2>/dev/null
  ) >/dev/null
  paste -sd' ' "${root}/out"
}

check "released: the published version from GHCR" \
  "ref=oci://ghcr.io/kubemoot/charts/kubemoot-operator version=1.2.3 checkout=operator-chart-v1.2.3 subject=chart 1.2.3 scaffold_dir=.ci/test/quickstart" \
  "$(run choose REGISTRY=ghcr.io/kubemoot CHART_VERSION=1.2.3)"
check "a version given is not looked up" "0" "$(grep -c '^helm show' "$LOG")"
check "no version: the registry's highest is looked up" "version=1.2.3" \
  "$(run choose REGISTRY=ghcr.io/kubemoot | tr ' ' '\n' | grep '^version=')"
check "the lookup asks the release registry, over HTTPS" "helm show chart oci://ghcr.io/kubemoot/charts/kubemoot-operator" "$(cat "$LOG")"
check "rehearsal: the verdict subject names it" "subject=rehearsal chart 1.2.3-rc.4" \
  "$(run choose REGISTRY=localhost:5001/kubemoot CHART_VERSION=1.2.3-rc.4 REHEARSAL=true | tr ' ' '\n' | paste -sd' ' | sed -n 's/.*\(subject=rehearsal chart [^ ]*\).*/\1/p')"
check "rehearsal: the candidate's own tag supplies the installer manifests" "checkout=operator-chart-v1.2.3-rc.4" \
  "$(grep -o 'checkout=[^ ]*' "${root}/out")"
check "a rehearsal without a candidate version fails" "1" "$(REGISTRY=localhost:5001/kubemoot SCAFFOLD_DIR=d REHEARSAL=true bash "${here}/quickstart-released.sh" choose >/dev/null 2>&1 && echo 0 || echo 1)"
check "no chart found fails" "1" "$(REGISTRY=ghcr.io/x SCAFFOLD_DIR=d STUB_VERSION='' bash "${here}/quickstart-released.sh" choose >/dev/null 2>&1 && echo 0 || echo 1)"
check "an empty lookup names the registry" "1" \
  "$(unset CHART_VERSION; REGISTRY=ghcr.io/x SCAFFOLD_DIR=d STUB_VERSION='' bash "${here}/quickstart-released.sh" choose 2>&1 | grep -c 'no published chart found at oci://ghcr.io/x/charts/kubemoot-operator')"

# images: one list, the same call for both registries; a local registry is plain HTTP.
: > "$LOG"
REGISTRY=ghcr.io/kubemoot CHART_REF=oci://ghcr.io/kubemoot/charts/kubemoot-operator VERSION=1.2.3 bash "${here}/quickstart-released.sh" images >/dev/null
check "images: helm template of the pinned version" "1" "$(grep -c '^helm template q oci://ghcr.io/kubemoot/charts/kubemoot-operator --version 1.2.3 --values quickstart/operator-values.yaml$' "$LOG")"
: > "$LOG"
REGISTRY=localhost:5001/kubemoot CHART_REF=oci://localhost:5001/kubemoot/charts/kubemoot-operator VERSION=1.2.3-rc.4 bash "${here}/quickstart-released.sh" images >/dev/null
check "images: a local registry is read over plain HTTP" "1" "$(grep -c -- '--plain-http$' "$LOG")"
check "images: the core check runs on the list" "1" \
  "$(REGISTRY=ghcr.io/kubemoot CHART_REF=x VERSION=1 bash "${here}/quickstart-released.sh" images | grep -c agent-runtime)"

# RELEASE_DIR: the release is checked out in its own path (release/), so the values and the installer manifests are there.
: > "$LOG"
REGISTRY=ghcr.io/kubemoot CHART_REF=oci://ghcr.io/kubemoot/charts/kubemoot-operator VERSION=1.2.3 RELEASE_DIR=release bash "${here}/quickstart-released.sh" images >/dev/null
check "images: the values come from the release checkout's path" "1" "$(grep -c -- '--values release/quickstart/operator-values.yaml$' "$LOG")"
: > "$LOG"
REGISTRY=ghcr.io/kubemoot CHART_REF=x VERSION=1.2.3 RELEASE_DIR=release VALUES=other/values.yaml bash "${here}/quickstart-released.sh" images >/dev/null
check "images: a VALUES of the caller wins over the release path" "1" "$(grep -c -- '--values other/values.yaml$' "$LOG")"
check "install-args: the installer manifests are in the release checkout's path" "--version 1.2.3 --source oci://ghcr.io/kubemoot --manifests release/quickstart" \
  "$(REGISTRY=ghcr.io/kubemoot VERSION=1.2.3 RELEASE_DIR=release bash "${here}/quickstart-released.sh" install-args | paste -sd' ')"
check "install-args: an empty RELEASE_DIR is the workspace root" "--version 1.2.3 --source oci://ghcr.io/kubemoot --manifests quickstart" \
  "$(REGISTRY=ghcr.io/kubemoot VERSION=1.2.3 RELEASE_DIR='' bash "${here}/quickstart-released.sh" install-args | paste -sd' ')"

# install-args: the same flags for both, the registry apart.
check "install-args: GHCR" "--version 1.2.3 --source oci://ghcr.io/kubemoot --manifests quickstart" \
  "$(REGISTRY=ghcr.io/kubemoot VERSION=1.2.3 bash "${here}/quickstart-released.sh" install-args | paste -sd' ')"
check "install-args: the rehearsal's registry, plain HTTP with kmoot's insecure flag" "--version 1.2.3-rc.4 --source oci+http://localhost:5001/kubemoot --manifests quickstart --insecure-registry" \
  "$(REGISTRY=localhost:5001/kubemoot VERSION=1.2.3-rc.4 bash "${here}/quickstart-released.sh" install-args | paste -sd' ')"
check "install-args: GHCR gets no insecure flag" "0" "$(REGISTRY=ghcr.io/kubemoot VERSION=1.2.3 bash "${here}/quickstart-released.sh" install-args | grep -c insecure)"
check "install-args without a version fails" "1" "$(REGISTRY=x bash "${here}/quickstart-released.sh" install-args >/dev/null 2>&1 && echo 0 || echo 1)"
check "an unknown mode is a usage error" "64" "$(bash "${here}/quickstart-released.sh" nope >/dev/null 2>&1 && echo 0 || echo "$?")"

# check-verdict: a rehearsal that did not run is not a pass, whatever its job reported.
verdict_status() { VERSION=1.2.3-rc.4 VERDICTS="$1" bash "${here}/quickstart-released.sh" check-verdict >/dev/null 2>&1 && echo 0 || echo 1; }
check "check-verdict: one pass for the rehearsal of the version" "0" "$(verdict_status 'PASS:rehearsal chart 1.2.3-rc.4')"
check "check-verdict: no verdict (the rehearsal was skipped) fails" "1" "$(verdict_status '')"
check "check-verdict: a failure fails" "1" "$(verdict_status 'FAIL:rehearsal chart 1.2.3-rc.4')"
check "check-verdict: another version fails" "1" "$(verdict_status 'PASS:rehearsal chart 1.2.3-rc.3')"
check "check-verdict: the published chart's verdict is not a rehearsal" "1" "$(verdict_status 'PASS:chart 1.2.3-rc.4')"
check "check-verdict: one pass among several copies fails" "1" "$(verdict_status 'PASS:rehearsal chart 1.2.3-rc.4|PASS:rehearsal chart 1.2.3-rc.4')"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
