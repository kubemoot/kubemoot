#!/usr/bin/env bash
# Render tests for the shared catalog's read grant (templates/catalog-reader.yaml): by default a Role
# in the operator's namespace that reads only the four catalog kinds, bound to system:authenticated;
# with catalog.readableByAuthenticated=false neither renders. Needs helm and yq.
# Run from anywhere: operator/chart/test-catalog-reader.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
render() { helm template km "$chart" --namespace km-system "$@"; }
pick() { yq -N "select(.kind == \"$2\" and .metadata.name == \"km-kubemoot-operator-catalog-reader\") | $3" <<<"$1"; }

out="$(render)"
[ "$(pick "$out" Role .metadata.namespace)" = km-system ] || fail "the Role is not in the operator's namespace"
[ "$(pick "$out" Role '.rules | length')" = 1 ] || fail "the Role has more than one rule"
[ "$(pick "$out" Role '.rules[0].apiGroups[0]')" = kubemoot.ai ] || fail "the Role reads another API group"
[ "$(pick "$out" Role '.rules[0].resources | sort | join(",")')" = "embeddingmodels,mcpcatalogs,models,modelservers" ] || fail "the Role reads other kinds than the catalog"
[ "$(pick "$out" Role '.rules[0].verbs | join(",")')" = "get,list,watch" ] || fail "the Role grants more than read"
[ "$(pick "$out" RoleBinding .metadata.namespace)" = km-system ] || fail "the binding is not in the operator's namespace"
[ "$(pick "$out" RoleBinding .roleRef.name)" = km-kubemoot-operator-catalog-reader ] || fail "the binding names another Role"
[ "$(pick "$out" RoleBinding '.subjects | length')" = 1 ] || fail "the binding has more than one subject"
[ "$(pick "$out" RoleBinding '.subjects[0].kind + "/" + .subjects[0].name')" = Group/system:authenticated ] || fail "the binding is not to system:authenticated"

out="$(render --set catalog.readableByAuthenticated=false)"
[ -z "$(pick "$out" Role .metadata.name)" ] || fail "the Role renders with the grant off"
[ -z "$(pick "$out" RoleBinding .metadata.name)" ] || fail "the binding renders with the grant off"
echo "ok: catalog reader render tests"
