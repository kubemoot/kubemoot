#!/usr/bin/env bash
# shellcheck disable=SC2016  # the fixture scripts are written verbatim, with their own $ROOT
# Tests run-shell-tests.sh against a fixture tree.
# Usage: bash .github/scripts/test-run-shell-tests.sh   (exit 0 = all passed)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
script="${here}/run-shell-tests.sh"
failures=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi; }

work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
mkdir -p "$work/.github/scripts" "$work/k8s/tests/job" "$work/harness-shim"
w() { printf '%s\n' "$2" > "$work/$1"; }
w .github/scripts/test-a.sh '#!/usr/bin/env bash
echo ran-a >> "$ROOT/log"'
w .github/scripts/test-b.sh '#!/usr/bin/env bash
# tier: medium (slow)
echo ran-b >> "$ROOT/log"'
w k8s/tests/c.test.sh '#!/usr/bin/env bash
# tier: long
echo ran-c >> "$ROOT/log"'
w k8s/tests/job/d.test.sh '#!/usr/bin/env bash
echo ran-d >> "$ROOT/log"'
w harness-shim/test-e.sh '#!/usr/bin/env bash
# tier: medium
echo ran-e >> "$ROOT/log"; exit 1'
w .github/scripts/test-osv-ignores.sh '#!/usr/bin/env bash
echo never'
w k8s/tests/test-cluster.sh '#!/usr/bin/env bash
echo cluster >> "$ROOT/log"'
w .github/scripts/helper.sh '#!/usr/bin/env bash
echo not-a-test'
export ROOT="$work"

check "short lists the unmarked tests" ".github/scripts/test-a.sh,k8s/tests/job/d.test.sh" "$(bash "$script" list short | paste -sd,)"
check "medium lists the marked tests" ".github/scripts/test-b.sh,harness-shim/test-e.sh" "$(bash "$script" list medium | paste -sd,)"
check "tiers combine" ".github/scripts/test-a.sh,.github/scripts/test-b.sh,harness-shim/test-e.sh,k8s/tests/job/d.test.sh,k8s/tests/c.test.sh" \
  "$(bash "$script" list short medium long | paste -sd, | sed 's/,k8s\/tests\/c.test.sh//;s/$/,k8s\/tests\/c.test.sh/')"
check "a test with its own step and a helper are not listed" "0" "$(bash "$script" list short medium long | grep -c 'osv-ignores\|helper\|test-cluster')"

check "short runs only short tests" "ran-a ran-d" "$(bash "$script" short >/dev/null; sort "$work/log" | paste -sd' ')"
rm -f "$work/log"
check "a failing test fails the run" 1 "$(bash "$script" medium >/dev/null 2>&1 && echo 0 || echo $?)"
check "a failing test does not stop the others" "ran-b ran-e" "$(sort "$work/log" | paste -sd' ')"
check "no tier is a usage error" 64 "$(bash "$script" >/dev/null 2>&1 && echo 0 || echo $?)"
check "an unknown tier is a usage error" 64 "$(bash "$script" huge >/dev/null 2>&1 && echo 0 || echo $?)"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
