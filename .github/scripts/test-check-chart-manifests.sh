#!/usr/bin/env bash
# Tests for check-chart-manifests.sh against small rendered manifests.
# Usage: bash .github/scripts/test-check-chart-manifests.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
script="${here}/check-chart-manifests.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0

# expect NAME WANT_RC WANT_TEXT FILE: the script's exit status and, when WANT_TEXT is not empty,
# a line of its output containing it.
expect() {
  local name="$1" want_rc="$2" want_text="$3" file="$4" out rc=0
  out="$(bash "$script" "$file" 2>&1)" || rc=$?
  if [ "$rc" != "$want_rc" ] || { [ -n "$want_text" ] && ! grep -qF -- "$want_text" <<<"$out"; }; then
    echo "FAIL ${name}: rc=${rc} (want ${want_rc}) output: ${out}"
    failures=$((failures + 1))
  else
    echo "ok   ${name}"
  fi
}

cat >"$work/clean.yaml" <<'Y'
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: reader}
rules:
  - apiGroups: [""]
    resources: [pods]
    verbs: [get, list]
---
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
expect "clean manifest passes" 0 "" "$work/clean.yaml"

cat >"$work/verbs.yaml" <<'Y'
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {name: admin}
rules:
  - apiGroups: [""]
    resources: [pods]
    verbs: ["*"]
Y
expect "wildcard verb" 1 "Role/admin: RBAC rule with a wildcard (S6867)" "$work/verbs.yaml"

cat >"$work/groups.yaml" <<'Y'
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: all}
rules:
  - apiGroups: ["*"]
    resources: ["*"]
    verbs: [get]
Y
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
expect "missing limits" 1 "StatefulSet/db container pg: no resource limits (S6870)" "$work/nolimits.yaml"
expect "missing requests on an init container" 1 "StatefulSet/db container init: no resource requests (S6897)" "$work/nolimits.yaml"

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
expect "cron job container" 1 "CronJob/nightly container run: no resource limits (S6870)" "$work/cron.yaml"

printf -- '---\n---\n' >"$work/empty.yaml"
expect "empty documents are skipped" 0 "" "$work/empty.yaml"

if [ "$failures" -gt 0 ]; then
  echo "${failures} failed"
  exit 1
fi
echo "all passed"
