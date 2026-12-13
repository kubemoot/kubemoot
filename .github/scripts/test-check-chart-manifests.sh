#!/usr/bin/env bash
# Tests for check-chart-manifests.sh against small rendered manifests.
# Usage: bash .github/scripts/test-check-chart-manifests.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
script="${here}/check-chart-manifests.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0

# expect NAME WANT_RC WANT_TEXT FILE...: the script's exit status and, when WANT_TEXT is not
# empty, a line of its output containing it. CHECK_EXCEPTIONS in the environment is passed on.
expect() {
  local name="$1" want_rc="$2" want_text="$3" out rc=0
  shift 3
  out="$(bash "$script" "$@" 2>&1)" || rc=$?
  if [ "$rc" != "$want_rc" ] || { [ -n "$want_text" ] && ! grep -qF -- "$want_text" <<<"$out"; }; then
    echo "FAIL ${name}: rc=${rc} (want ${want_rc}) output: ${out}"
    failures=$((failures + 1))
  else
    echo "ok   ${name}"
  fi
}

# Every manifest holds this clean Deployment, so a render with no workload stays distinct.
cat >"$work/base.yaml" <<'Y'
apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  template:
    spec:
      containers:
        - name: app
          resources:
            requests: {cpu: 10m, memory: 32Mi}
            limits: {memory: 64Mi}
Y
# with_base NAME: NAME.part followed by the clean Deployment, as NAME.yaml.
with_base() { { cat "$work/$1.part"; echo '---'; cat "$work/base.yaml"; } >"$work/$1.yaml"; }

cat >"$work/clean.part" <<'Y'
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: reader}
rules:
  - apiGroups: [""]
    resources: [pods]
    verbs: [get, list]
Y
with_base clean
expect "clean manifest passes" 0 "" "$work/clean.yaml"

cat >"$work/verbs.part" <<'Y'
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {name: admin}
rules:
  - apiGroups: [""]
    resources: [pods]
    verbs: ["*"]
Y
with_base verbs
expect "wildcard verb" 1 "Role/admin: RBAC rule with a wildcard (S6867)" "$work/verbs.yaml"

cat >"$work/groups.part" <<'Y'
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: all}
rules:
  - apiGroups: ["*"]
    resources: ["*"]
    verbs: [get]
Y
with_base groups
expect "wildcard group and resource" 1 "ClusterRole/all: RBAC rule with a wildcard" "$work/groups.yaml"

cat >"$work/nolimits.yaml" <<'Y'
apiVersion: apps/v1
kind: StatefulSet
metadata: {name: db}
spec:
  template:
    spec:
      containers:
        - name: pg
          resources:
            requests: {cpu: 10m}
      initContainers:
        - name: init
Y
expect "missing limits" 1 "StatefulSet/db: container pg: no resource limits (S6870)" "$work/nolimits.yaml"
expect "missing requests on an init container" 1 "StatefulSet/db: container init: no resource requests (S6897)" "$work/nolimits.yaml"

cat >"$work/cron.yaml" <<'Y'
apiVersion: batch/v1
kind: CronJob
metadata: {name: nightly}
spec:
  jobTemplate:
    spec:
      template:
        spec:
          containers:
            - name: run
Y
expect "cron job container" 1 "CronJob/nightly: container run: no resource limits (S6870)" "$work/cron.yaml"

# A tool or render failure must not read as clean.
printf -- '---\n---\n' >"$work/empty.yaml"
expect "an empty render fails" 64 "no workload" "$work/empty.yaml"
cp "$work/clean.part" "$work/norole.yaml"
expect "a render with RBAC only and no workload fails" 64 "" "$work/norole.yaml"
printf 'kind: [unclosed\n  - : :\n' >"$work/broken.yaml"
expect "a parse error fails" 64 "cannot parse" "$work/broken.yaml"
expect "a missing file fails" 64 "" "$work/does-not-exist.yaml"

# Exceptions: kind/name|rule|reason.
echo 'Role/admin|S6867|accepted for the test' >"$work/accept.txt"
CHECK_EXCEPTIONS="$work/accept.txt" expect "a listed wildcard passes" 0 "" "$work/verbs.yaml"
CHECK_EXCEPTIONS="$work/accept.txt" expect "an unlisted wildcard still fails" 1 "ClusterRole/all" "$work/groups.yaml"
CHECK_EXCEPTIONS="$work/accept.txt" expect "a stale exception fails" 1 "stale exception, it matches no finding: Role/admin|S6867" "$work/clean.yaml"
printf '# a comment\n\nRole/admin|S6867|why\n' >"$work/commented.txt"
CHECK_EXCEPTIONS="$work/commented.txt" expect "comments and blank lines are skipped" 0 "" "$work/verbs.yaml"
echo 'not an exception line' >"$work/badline.txt"
CHECK_EXCEPTIONS="$work/badline.txt" expect "a malformed exception line fails" 64 "bad exception line" "$work/verbs.yaml"
CHECK_EXCEPTIONS="$work/missing.txt" expect "a missing exception file fails" 64 "" "$work/verbs.yaml"

if [ "$failures" -gt 0 ]; then
  echo "${failures} failed"
  exit 1
fi
echo "all passed"
