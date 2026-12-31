#!/usr/bin/env bash
# tier: short
# The push gate (scripts/verify.sh --push) lints and compiles and runs no test.
set -euo pipefail
cd "$(dirname "$0")/../.."
fails=0
check() { # NAME PROJECT WANTED-TEXT
  local out
  out="$(VERIFY_DRY_RUN=1 scripts/verify.sh --push "$2" 2>&1)" || { echo "FAIL $1: exit"; fails=$((fails + 1)); return; }
  case "${out}" in *"$3"*) ;; *) echo "FAIL $1: no '$3' in: ${out}"; fails=$((fails + 1)) ;; esac
  if grep -Eq '^\+ .*(go test|gradlew build|npm test|npm run verify|unittest|test-short|run-shell-tests|chart/test-)' <<<"${out}"; then
    echo "FAIL $1: the push gate runs a test: ${out}"; fails=$((fails + 1))
  fi
}
check "operator lints" operator "+ make -C operator lint"
check "a Go module vets and lints" moot-store "+ go vet ./..."
check "a Gradle project checks style and compiles" agent-runtime "+ ./gradlew checkstyleMain checkstyleTest compileTestJava"
check "the chart lints" chart "+ helm lint operator/chart/kubemoot-operator"
check "the release scripts are linted" release-scripts "+ lint_shell_scripts"
check "the dashboard type-checks and lints" dashboard "+ npm run lint"
if VERIFY_DRY_RUN=1 scripts/verify.sh --push no-such-project >/dev/null 2>&1; then
  echo "FAIL an unknown project is refused"; fails=$((fails + 1))
fi
# The full gate still runs the tests.
grep -q 'go test -short ./...' scripts/verify.sh || { echo "FAIL the full gate lost its Go tests"; fails=$((fails + 1)); }
grep -q './gradlew build' scripts/verify.sh || { echo "FAIL the full gate lost its Gradle build"; fails=$((fails + 1)); }
[ "${fails}" -eq 0 ] && echo "verify-push: all checks passed"
exit "${fails}"
