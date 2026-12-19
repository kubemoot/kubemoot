#!/usr/bin/env bash
# Tests for check-go-tidy.sh with a stub go. Run: scripts/check-go-tidy.test.sh
set -euo pipefail

script="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/check-go-tidy.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0
UNTIDY_MARK=untidy
BROKEN_MARK=broken

pass() { echo "ok - $1"; }
fail() { echo "not ok - $1" >&2; failures=$((failures + 1)); }

# The stub go: `go mod tidy -diff` prints a diff and fails in a directory that holds a file named untidy, fails with
# a message on stderr and no diff where a file named broken is, and passes elsewhere. go.sum is never needed.
cat >"$work/go" <<STUB
#!/usr/bin/env bash
[ "\$*" = "mod tidy -diff" ] || exit 64
if [ -e "$BROKEN_MARK" ]; then echo "go: downloading example.com/x: dial tcp: lookup example.com: no such host" >&2; echo "second line" >&2; exit 1; fi
if [ -e "$UNTIDY_MARK" ]; then echo "--- go.mod"; echo "+++ go.mod.tidy"; exit 1; fi
exit 0
STUB
chmod +x "$work/go"

# module <dir> [untidy]: a module directory in the tree.
module() {
  mkdir -p "$work/t/$1"
  : >"$work/t/$1/go.mod"
  if [ "${2:-}" = untidy ]; then : >"$work/t/$1/$UNTIDY_MARK"; fi
  if [ "${2:-}" = broken ]; then : >"$work/t/$1/$BROKEN_MARK"; fi
}
run() { GO="$work/go" "$script" "$work/t" 2>&1; }
status_of() { run >/dev/null && echo 0 || echo $?; }

mkdir -p "$work/t"
if [ "$(status_of)" = 0 ]; then pass "a tree with no module passes"; else fail "a tree with no module is refused"; fi

module operator
module crew-liaison
if [ "$(status_of)" = 0 ]; then pass "tidy modules pass"; else fail "tidy modules are refused"; fi

module moot-store untidy
out="$(run || true)"
if [ "$(status_of)" = 1 ]; then pass "one drifted module fails"; else fail "one drifted module was accepted"; fi
if grep -q 'moot-store is not tidy' <<<"$out" && ! grep -q 'operator is not tidy' <<<"$out"; then
  pass "only the drifted module is named"
else
  fail "the drifted module is not named alone: $out"
fi

module workspace-access untidy
out="$(run || true)"
if grep -q 'moot-store is not tidy' <<<"$out" && grep -q 'workspace-access is not tidy' <<<"$out"; then
  pass "every drifted module is named"
else
  fail "not every drifted module is named: $out"
fi

# The architecture directory holds sample modules that are never tidy.
rm -rf "$work/t"
module operator
module architecture/fixtures/sample untidy
if [ "$(status_of)" = 0 ]; then pass "the architecture fixtures are skipped"; else fail "the architecture fixtures were checked"; fi

# A module with no go.sum is checked like any other.
rm -rf "$work/t"
module nosum untidy
if [ ! -e "$work/t/nosum/go.sum" ] && [ "$(status_of)" = 1 ]; then pass "a module with no go.sum is checked"; else fail "a module with no go.sum was skipped"; fi
rm -rf "$work/t"
module nosum
if [ "$(status_of)" = 0 ]; then pass "a tidy module with no go.sum passes"; else fail "a tidy module with no go.sum is refused"; fi

# A go that fails without a diff could not check the module: that is not drift.
rm -rf "$work/t"
module operator
module moot-store broken
out="$(run || true)"
if [ "$(status_of)" = 2 ]; then pass "a go error exits 2"; else fail "a go error did not exit 2"; fi
if grep -q 'could not check moot-store: go: downloading example.com/x' <<<"$out" && ! grep -q 'second line' <<<"$out" && ! grep -q 'is not tidy' <<<"$out"; then
  pass "a go error is reported as could not check, with its first stderr line"
else
  fail "a go error is not reported as could not check: $out"
fi
module crew-liaison untidy
out="$(run || true)"
if grep -q 'crew-liaison is not tidy' <<<"$out" && grep -q 'could not check moot-store' <<<"$out" && [ "$(status_of)" = 2 ]; then
  pass "drift and an error are both reported, and the error decides the exit"
else
  fail "drift and error together are wrong: $out"
fi
rm -rf "$work/t"
module operator

out="$(GO="$work/no-such-go" "$script" "$work/t" 2>&1 || true)"
code="$(GO="$work/no-such-go" "$script" "$work/t" >/dev/null 2>&1 && echo 0 || echo $?)"
if [ "$code" = 2 ] && grep -q 'is not installed' <<<"$out"; then pass "a missing go exits 2 and says so"; else fail "a missing go was not reported (exit $code): $out"; fi

[ "$failures" -eq 0 ] || { echo "$failures failed" >&2; exit 1; }
echo "all passed"
