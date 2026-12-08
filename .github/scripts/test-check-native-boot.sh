#!/usr/bin/env bash
# Tests for check-native-boot.sh with a fake binary and a fake curl: a clean start passes, a
# static-init config mismatch and an early exit fail, and the run's environment reaches the binary.
# Usage: bash .github/scripts/test-check-native-boot.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
script="${here}/check-native-boot.sh"

failures=0
check() {
  local name="$1" want="$2" got="$3"
  if [ "$want" = "$got" ]; then
    echo "ok   ${name}"
  else
    echo "FAIL ${name}: want [${want}] got [${got}]"
    failures=$((failures + 1))
  fi
}

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "${work}/bin"

# The fake curl answers the liveness probe only when FAKE_LIVE is 1.
cat > "${work}/bin/curl" <<'CURL'
#!/usr/bin/env bash
[ "${FAKE_LIVE:-1}" = "1" ] || exit 1
case "$*" in *placement/v1*) printf '%s' "${FAKE_CODE:-503}" ;; esac
CURL
chmod +x "${work}/bin/curl"

# The fake binary behaves as FAKE_MODE says: ok stays up, mismatch logs the Quarkus refusal and
# stays up (the real one exits, the check must also catch a log line), exit stops at once.
cat > "${work}/app" <<'APP'
#!/usr/bin/env bash
echo "holder=${HOLDER:-unset}"
case "${FAKE_MODE:-ok}" in
  mismatch) echo "A runtime config property value differs from the value that was injected during the static intialization phase" ;;
  exit) exit 3 ;;
esac
sleep 30
APP
chmod +x "${work}/app"

run() { PATH="${work}/bin:${PATH}" bash "$script" "$@" > "${work}/run.log" 2>&1 && echo 0 || echo $?; }

check "a clean start passes" 0 "$(FAKE_MODE=ok run "${work}/app" 18999 HOLDER=h1)"
check "the pass names the environment" 1 "$(grep -c 'HOLDER=h1' "${work}/run.log")"
check "a static-init mismatch fails" 1 "$(FAKE_MODE=mismatch FAKE_LIVE=0 run "${work}/app" 18999 HOLDER=h1)"
check "the failure names the cause" 1 "$(grep -c 'read during static init' "${work}/run.log")"
check "a placement request answered 500 fails" 1 "$(FAKE_CODE=500 run "${work}/app" 18999)"
check "a placement request answered 200 passes" 0 "$(FAKE_CODE=200 run "${work}/app" 18999)"
check "an early exit fails" 1 "$(FAKE_MODE=exit FAKE_LIVE=0 run "${work}/app" 18999)"
check "the failure says it exited" 1 "$(grep -c 'exited during startup' "${work}/run.log")"
check "a missing binary fails" 1 "$(run "${work}/nothing" 18999)"
check "too few arguments fail" 1 "$(run "${work}/app")"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
