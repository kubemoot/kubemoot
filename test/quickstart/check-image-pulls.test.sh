#!/usr/bin/env bash
# Tests for check-image-pulls.sh, with kubectl stubbed by a shell function.
# Usage: bash test/quickstart/check-image-pulls.test.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=check-image-pulls.sh
source "$here/check-image-pulls.sh"
failures=0

check() {
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi
}

# kubectl stub: the waiting containers come from $WAITING, one per line.
kubectl() { printf '%s' "$WAITING"; }
pause() { WAITING="${AFTER-}"; }
PULL_WAIT_SECONDS=0

WAITING=""
check "no waiting container passes" 0 "$(main >/dev/null 2>&1; echo $?)"
WAITING=$'hello/crew-1 agent ContainerCreating img:1\n'
check "a container still being created past the safety net is not a failure" 0 "$(main >/dev/null 2>&1; echo $?)"
PULL_WAIT_SECONDS=60
WAITING=$'hello/crew-1 agent ContainerCreating img:1\n' AFTER=""
check "a container that finishes creating passes after the wait" 0 "$(main >/dev/null 2>&1; echo $?)"
WAITING=$'hello/store-0 store ContainerCreating img:1\n' AFTER=$'hello/store-0 store ImagePullBackOff img:1\n'
check "a pod that goes from creating to ImagePullBackOff fails" 1 "$(main >/dev/null 2>&1; echo $?)"
PULL_WAIT_SECONDS=0 AFTER=""
WAITING=$'hello/store-0 store ImagePullBackOff ghcr.io/kubemoot/moot-store:1\n'
check "ImagePullBackOff fails" 1 "$(main >/dev/null 2>&1; echo $?)"
check "the pod, container, reason and image are named" \
  "  hello/store-0 store ImagePullBackOff ghcr.io/kubemoot/moot-store:1" "$(main 2>&1 >/dev/null | tail -n 1)"
WAITING=$'a/b c ErrImagePull i:1\n'
check "ErrImagePull fails" 1 "$(main >/dev/null 2>&1; echo $?)"
WAITING=$'a/b init InvalidImageName :bad\n'
check "InvalidImageName fails" 1 "$(main >/dev/null 2>&1; echo $?)"
WAITING=$'a/ok c CrashLoopBackOff i:1\na/bad c ImagePullBackOff i:2\n'
check "only the pull failure is named among other waits" "  a/bad c ImagePullBackOff i:2" "$(main 2>&1 >/dev/null | tail -n 1)"
# shellcheck disable=SC2123 # an empty search path is the point
check "a missing kubectl exits 2" 2 "$(unset -f kubectl; PATH=/nonexistent; (main >/dev/null 2>&1); echo $?)"

if [ "$failures" -ne 0 ]; then echo "$failures failed"; exit 1; fi
echo "all passed"
