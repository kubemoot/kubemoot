#!/usr/bin/env bash
# Tests ci-time-budget.sh against a fake gh that serves one canned check-runs answer.
# Usage: bash .github/scripts/test-ci-time-budget.sh   (exit 0 = all passed)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
script="${here}/ci-time-budget.sh"
failures=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi; }

work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
mkdir -p "${work}/bin"
SHA=1111111111111111111111111111111111111111
cat > "${work}/bin/gh" <<EOF2
#!/usr/bin/env bash
[ -f "${work}/answer.json" ] || exit 1
cat "${work}/answer.json"
EOF2
chmod +x "${work}/bin/gh"
run() { PATH="${work}/bin:${PATH}" GH_REPO=o/r BUDGET_SECONDS=480 bash "$script" "$SHA" 2>&1; echo "rc=$?"; }
cr() { printf '{"name":"%s","started_at":"2026-11-29T10:%s:00Z","completed_at":"2026-11-29T10:%s:00Z"}' "$1" "$2" "$3"; }
answer() { printf '{"check_runs":[%s]}\n' "$1" > "${work}/answer.json"; }

answer "$(cr unit 00 03),$(cr lint 00 02)"
out="$(run)"
check "a run inside the budget says so and warns nothing" "0" "$(grep -c '::warning' <<<"$out")"
check "it exits 0" 1 "$(grep -c 'rc=0' <<<"$out")"
answer "$(cr unit 00 03),$(cr slow-suite 00 12),$(cr lint 00 02)"
out="$(run)"
check "a run over the budget warns" 1 "$(grep -c '::warning' <<<"$out")"
check "the warning names the slowest job first" 1 "$(grep -c 'Slowest jobs: slow-suite (720s), unit (180s), lint (120s)' <<<"$out")"
check "an over-budget run still exits 0" 1 "$(grep -c 'rc=0' <<<"$out")"
answer "$(cr unit 00 03),$(cr 'all-checks / all-checks' 00 20),$(cr time-budget 00 21),$(cr CodeQL 00 25)"
out="$(run)"
check "the gate, this job and CodeQL are not measured" 0 "$(grep -c '::warning' <<<"$out")"
answer "$(cr unit 00 03),$(cr 'Analyze (python)' 00 25)"
out="$(run)"
check "a CodeQL Analyze job is not measured" 0 "$(grep -c '::warning' <<<"$out")"
answer "$(cr unit 00 03),$(cr languages 00 25)"
out="$(run)"
check "the CodeQL languages job is not measured" 0 "$(grep -c '::warning' <<<"$out")"
answer ''
check "no check runs is not a warning" 0 "$(run | grep -c '::warning')"
rm -f "${work}/answer.json"
check "an unreadable answer is a notice, not a failure" 1 "$(run | grep -c 'rc=0')"
check "a short sha is a usage error" 64 "$(PATH="${work}/bin:${PATH}" GH_REPO=o/r bash "$script" abc >/dev/null 2>&1 && echo 0 || echo $?)"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
