#!/usr/bin/env bash
# Boot a native Quarkus binary with runtime configuration that differs from the build's defaults
# and fail when it does not start cleanly.
#
# A native image runs Quarkus static init while it is built. A bean created there (a REST provider
# or any @Singleton one reaches) reads its @ConfigProperty values from the build machine, and
# the pod's environment then differs from the value injected: Quarkus refuses to start with
# "A runtime config property value differs from the value that was injected during the static
# intialization phase". A boot with the defaults cannot show it; a boot with changed values does.
#
# The binary is expected to come up without NATS: the check waits for /q/health/live (liveness
# depends on neither NATS nor the lease) and fails if the process exits first, or its log holds the
# static-init mismatch.
#
# Usage: check-native-boot.sh BINARY PORT [NAME=VALUE ...]
#   BINARY        the native runner
#   PORT          the HTTP port to start it on
#   NAME=VALUE    environment for the run, chosen to differ from application.properties defaults
set -euo pipefail

fail() { echo "check-native-boot: $*" >&2; exit 1; }

[ "$#" -ge 2 ] || fail "usage: check-native-boot.sh BINARY PORT [NAME=VALUE ...]"
binary="$1" port="$2"; shift 2
[ -x "$binary" ] || fail "not an executable file: ${binary}"

log="$(mktemp)"
pid=""
trap '[ -z "$pid" ] || kill "$pid" 2>/dev/null || true; rm -f "$log"' EXIT

env QUARKUS_HTTP_PORT="$port" "$@" "$binary" >"$log" 2>&1 &
pid=$!

for _ in $(seq 1 60); do
  if grep -q "differs from the value that was injected" "$log"; then
    cat "$log"
    fail "a runtime config value was read during static init; read it at runtime"
  fi
  if curl -sf "http://localhost:${port}/q/health/live" >/dev/null; then
    if grep -q "differs from the value that was injected" "$log"; then
      cat "$log"
      fail "a runtime config value was read during static init; read it at runtime"
    fi
    # A bean first used on a request is built here too. Without NATS the answer is 503 not_leader;
    # only a crash (no answer, an exited process, the mismatch in the log) fails.
    code="$(curl -s -o /dev/null -w '%{http_code}' "http://localhost:${port}/placement/v1/capacity" || true)"
    if grep -q "differs from the value that was injected" "$log" || ! kill -0 "$pid" 2>/dev/null; then
      cat "$log"
      fail "the binary failed on its first placement request"
    fi
    [ "$code" = "503" ] || [ "$code" = "200" ] || { cat "$log"; fail "placement/v1/capacity answered '${code}', want 503 or 200"; }
    echo "check-native-boot: started with $* and answered /q/health/live and placement/v1 (${code})"
    exit 0
  fi
  if ! kill -0 "$pid" 2>/dev/null; then
    cat "$log"
    fail "the native binary exited during startup"
  fi
  sleep 1
done
cat "$log"
fail "no answer on /q/health/live within 60s"
