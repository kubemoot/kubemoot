#!/usr/bin/env bash
# Tests staging-verdict.sh: what Staging records on a commit.
# Usage: bash .github/scripts/test-staging-verdict.sh   (exit 0 = all passed)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
script="${here}/staging-verdict.sh"
failures=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi; }
v() { bash "$script" "$1" "$2" | paste -sd'|'; }

ok='{"go":{"result":"success"},"java":{"result":"success"}}'
check "a full run that passed records staging" "success|staging|passed: go, java" "$(v true "$ok")"
check "a full run with a failure records a failed staging" "failure|staging|failed: java" \
  "$(v true '{"go":{"result":"success"},"java":{"result":"failure"}}')"
check "a cancelled job is a failure" "failure|staging|failed: go" "$(v true '{"go":{"result":"cancelled"},"java":{"result":"success"}}')"
check "a full run that skipped a job is a failure" "failure|staging|a full run skipped: fuzz" \
  "$(v true '{"go":{"result":"success"},"fuzz":{"result":"skipped"}}')"
check "a partial run records staging/partial, never staging" "success|staging/partial|passed: go" \
  "$(v false '{"go":{"result":"success"},"fuzz":{"result":"skipped"}}')"
check "a partial run with a failure records the failure under partial" "failure|staging/partial|failed: go" \
  "$(v false '{"go":{"result":"failure"},"fuzz":{"result":"skipped"}}')"
check "a run where nothing ran is a failure" "failure|staging/partial|nothing ran" "$(v false '{"go":{"result":"skipped"}}')"
long="$(jq -nc '[range(0;30)|{key:("job-number-"+tostring),value:{result:"failure"}}]|from_entries')"
check "the description is cut to 140 characters" 140 "$(bash "$script" true "$long" | sed -n 3p | tr -d '\n' | wc -c)"
check "a bad flag is a usage error" 64 "$(bash "$script" maybe "$ok" >/dev/null 2>&1 && echo 0 || echo $?)"
check "bad needs is a usage error" 64 "$(bash "$script" true 'nope' >/dev/null 2>&1 && echo 0 || echo $?)"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
