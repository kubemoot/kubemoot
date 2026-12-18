#!/usr/bin/env bash
# Behavior test for the retired CRDs hook script, the very text the chart's Job runs, with a stubbed
# kubectl on PATH. Run from anywhere: operator/chart/test-retired-crds-script.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
script="$here/kubemoot-operator/scripts/retire-crds.sh"
stubs="$(mktemp -d)"
trap 'rm -rf "$stubs"' EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }

# The stub kubectl reads its world from env: GROUP (empty: the CRD is absent, "ERR": any error),
# OBJECTS (lines), LIST_FAILS. It records every call in $stubs/calls.
cat >"$stubs/kubectl" <<'S'
#!/usr/bin/env bash
echo "$*" >>"$STUBS/calls"
case "$1 $2" in
  "get crd")
    [ "$GROUP" = ERR ] && { echo "Unable to connect to the server" >&2; exit 1; }
    [ -z "$GROUP" ] && { echo 'Error from server (NotFound): customresourcedefinitions "x" not found' >&2; exit 1; }
    echo -n "$GROUP" ;;
  "delete crd") [ "${DELETE_FAILS:-}" = 1 ] && exit 1; echo "deleted" ;;
  *) [ "${LIST_FAILS:-}" = 1 ] && { echo "forbidden" >&2; exit 1; }; [ -n "$OBJECTS" ] && printf '%s\n' "$OBJECTS"; exit 0 ;;
esac
S
chmod +x "$stubs/kubectl"

run() { # run <group> <objects>: sets out and rc
  : >"$stubs/calls"
  set +e
  out="$(STUBS="$stubs" PATH="$stubs:$PATH" GROUP="$1" OBJECTS="$2" RETIRED_CRDS="old.kubemoot.ai" bash "$script" 2>&1)"
  rc=$?
  set -e
}
deleted() { grep -q '^delete crd' "$stubs/calls"; }

run "" ""
[ "$rc" = 0 ] && grep -q 'already gone' <<<"$out" && ! deleted || fail "an absent CRD: rc=$rc out=$out"
run kubemoot.ai ""
[ "$rc" = 0 ] && deleted && grep -q 'retired and deleted' <<<"$out" || fail "a CRD with no objects is not deleted: rc=$rc out=$out"
run kubemoot.ai $'a/one\na/two'
[ "$rc" = 0 ] && ! deleted && grep -q '2 object(s) remain' <<<"$out" || fail "a CRD with objects: rc=$rc out=$out"
run example.com ""
[ "$rc" = 0 ] && ! deleted && grep -q 'not kubemoot.ai' <<<"$out" || fail "a CRD of another group: rc=$rc out=$out"
run ERR ""
[ "$rc" != 0 ] && ! deleted && grep -q 'cannot read it' <<<"$out" || fail "a kubectl error: rc=$rc out=$out"
LIST_FAILS=1 run kubemoot.ai ""
[ "$rc" != 0 ] && ! deleted && grep -q 'cannot be listed' <<<"$out" || fail "an unreadable list was read as empty: rc=$rc out=$out"
echo "ok"
