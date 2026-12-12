#!/usr/bin/env bash
# Tests for record-release-status.sh with gh stubbed.
# Usage: bash .github/scripts/test-record-release-status.sh   (exit 0 = all passed)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(mktemp -d)"
trap 'rm -rf "$root"' EXIT
mkdir -p "${root}/bin"
cat > "${root}/bin/gh" <<'EOF2'
#!/usr/bin/env bash
echo "gh $*" >> "$LOG"
EOF2
chmod +x "${root}/bin/gh"
export PATH="${root}/bin:${PATH}" LOG="${root}/calls.log" GH_REPO=kubemoot/kubemoot RUN_URL=https://example.test/run/1
failures=0
check() {
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi
}
sha=$(printf 'a%.0s' {1..40})
# record NEEDS [CONTEXT]: the exit status of the script.
record() { : > "$LOG"; bash "${here}/record-release-status.sh" "$sha" "${2:-release/rehearsal}" "$1" >/dev/null 2>&1 && echo 0 || echo "$?"; }

check "all jobs succeeded: recorded success, exit 0" "0" "$(record '{"a":{"result":"success"},"b":{"result":"success"}}')"
check "success is posted to the commit" "1" "$(grep -c "^gh api repos/kubemoot/kubemoot/statuses/${sha} -f state=success -f context=release/rehearsal " "$LOG")"
check "the run URL is the target" "1" "$(grep -c 'target_url=https://example.test/run/1' "$LOG")"
check "a failed job records failure, exit 1" "1" "$(record '{"a":{"result":"success"},"b":{"result":"failure"}}')"
check "failure is posted" "1" "$(grep -c 'state=failure' "$LOG")"
check "the description names the job" "1" "$(grep -c 'not passed: b failure' "$LOG")"
check "a skipped job is not a pass" "1" "$(record '{"a":{"result":"skipped"}}')"
check "a cancelled job is not a pass" "1" "$(record '{"a":{"result":"cancelled"}}')"
check "no jobs is a failure" "1" "$(record '{}')"
check "the dry run context is accepted" "0" "$(record '{"a":{"result":"success"}}' release/dry-run)"
check "another context is refused" "64" "$(record '{"a":{"result":"success"}}' staging)"
check "a short sha is refused" "64" "$(: > "$LOG"; bash "${here}/record-release-status.sh" abc release/rehearsal '{}' >/dev/null 2>&1 && echo 0 || echo "$?")"
check "needs that is not JSON is refused" "64" "$(record 'nope')"
check "a refusal posts nothing" "0" "$(wc -l < "$LOG" | tr -d ' ')"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
