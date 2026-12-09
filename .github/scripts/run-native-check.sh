#!/usr/bin/env bash
# Run the native agent-runtime binary against a stub MCP and model server and its own self-test.
#
# The native check needs no cluster: it starts stub-mcp-server.py on a local port, starts the
# binary with that server as its one MCP server and its OpenAI-compatible model endpoint and
# KUBEMOOT_NATIVE_SELFTEST=true, and fails unless
#   - the binary stays up and answers /q/health/live,
#   - its log holds NATIVE_SELFTEST_OK and no NATIVE_SELFTEST_FAILED (the self-test runs the code
#     paths native compilation can break: result type detection, YAML and JSON reading, record
#     binding; see NativeSelfTest.java),
#   - /tools, which makes the binary connect to the stub, lists the stub's tools, and
#   - /chat makes one real chat completion with those tools offered, through the OpenAI client
#     every model call uses, and answers with the stub's text and its usage.prompt_tokens (the
#     JSON written and read there depends on native-image reflection configuration).
# The binary needs no NATS for any of this.
#
# Usage: run-native-check.sh RUNNER_BINARY
# Environment: NATIVE_CHECK_PORT (binary's HTTP port, default 18080), NATIVE_CHECK_STUB_PORT
# (default 18081), NATIVE_CHECK_TOOLS (tools the stub serves, default 2),
# NATIVE_CHECK_START_SECONDS (wait for the binary and the stub, default 120),
# NATIVE_CHECK_BINARY_ARGS (extra arguments for the binary, e.g. -Djdk.httpclient.HttpClient.log=errors).
# Tested by test-run-native-check.sh.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
PORT="${NATIVE_CHECK_PORT:-18080}"
STUB_PORT="${NATIVE_CHECK_STUB_PORT:-18081}"
WANT_TOOLS="${NATIVE_CHECK_TOOLS:-2}"
START_SECONDS="${NATIVE_CHECK_START_SECONDS:-120}"

fail() { echo "::error::native check: $*" >&2; exit 1; }

# judge_log LOG: fails unless the self-test logged success and no failure.
judge_log() {
  if grep -q 'NATIVE_SELFTEST_FAILED' "$1"; then
    fail "the native self-test failed; a code path that depends on native-image configuration threw"
  fi
  grep -q 'NATIVE_SELFTEST_OK' "$1" || fail "the native self-test did not report success (no NATIVE_SELFTEST_OK in the log)"
}

# The stub's canned chat answer and prompt token count (CHAT_ANSWER, CHAT_PROMPT_TOKENS in stub-mcp-server.py).
CHAT_ANSWER="NATIVE_CHAT_OK"
CHAT_PROMPT_TOKENS=42

# judge_chat JSON: fails unless the /chat answer carries the stub's text and prompt token count.
judge_chat() {
  local tokens
  printf '%s' "$1" | grep -q "$CHAT_ANSWER" \
    || fail "the native binary's chat answer does not hold the model's text ${CHAT_ANSWER}: ${1:-no answer}"
  tokens="$(printf '%s' "$1" | grep -o '"inputTokens":[0-9]*' | head -n 1 | cut -d: -f2 || true)"
  [ "${tokens:-0}" -eq "$CHAT_PROMPT_TOKENS" ] \
    || fail "the native binary's chat answer reports ${tokens:-no} input tokens, want the model's usage.prompt_tokens ${CHAT_PROMPT_TOKENS}"
}

# tool_count JSON: the "count" of the /tools answer, 0 when absent.
tool_count() {
  local n
  n="$(printf '%s' "$1" | grep -o '"count":[0-9]*' | head -n 1 | cut -d: -f2 || true)"
  echo "${n:-0}"
}

# wait_live PID LOG: waits until /q/health/live answers; fails when the binary exits or the wait ends.
wait_live() {
  local pid="$1" log="$2" waited=0
  until curl -sf --max-time 5 "http://localhost:${PORT}/q/health/live" >/dev/null; do
    if ! kill -0 "$pid" 2>/dev/null; then
      cat "$log"
      fail "the native binary exited during startup"
    fi
    if [ "$waited" -ge "$START_SECONDS" ]; then
      cat "$log"
      fail "the native binary did not answer /q/health/live within ${START_SECONDS}s"
    fi
    sleep 1
    waited=$((waited + 1))
  done
}

# wait_stub PID: waits until the stub answers /ready (it accepts connections), a state the
# binary's first MCP connection depends on; fails when the stub exits or the wait ends.
wait_stub() {
  local pid="$1" waited=0
  until curl -sf --max-time 2 "http://127.0.0.1:${STUB_PORT}/ready" >/dev/null; do
    if ! kill -0 "$pid" 2>/dev/null || [ "$waited" -ge "$START_SECONDS" ]; then
      cat "${work}/stub.log"
      fail "the stub MCP server did not become ready on port ${STUB_PORT}"
    fi
    sleep 0.2
    waited=$((waited + 1))
  done
}

# Held outside main so the EXIT trap, which runs after main returns, can still stop them.
work="" stub="" runner=""
cleanup() {
  # Only a pid that was set: an empty or zero argument to kill would signal a process group.
  [ -z "$stub" ] || kill "$stub" 2>/dev/null || true
  [ -z "$runner" ] || kill "$runner" 2>/dev/null || true
  [ -z "$work" ] || rm -rf "$work"
}

main() {
  [ $# -eq 1 ] && [ -x "$1" ] || fail "usage: run-native-check.sh RUNNER_BINARY (an executable)"
  local binary tools count chat
  binary="$(readlink -f "$1")"
  work="$(mktemp -d)"
  python3 -I "${here}/stub-mcp-server.py" "$STUB_PORT" >"${work}/stub.log" 2>&1 &
  stub=$!
  trap cleanup EXIT
  wait_stub "$stub"

  local -a args=()
  read -ra args <<<"${NATIVE_CHECK_BINARY_ARGS:-}"
  KUBEMOOT_MCP_SERVERS_0__NAME=check \
  KUBEMOOT_MCP_SERVERS_0__ENDPOINT="http://127.0.0.1:${STUB_PORT}" \
  KUBEMOOT_MODEL_ENDPOINT="http://127.0.0.1:${STUB_PORT}/v1" \
  KUBEMOOT_MODEL_MODEL=native-check-model \
  KUBEMOOT_NATIVE_SELFTEST=true \
  QUARKUS_HTTP_PORT="$PORT" \
  KUBEMOOT_AGENT_NAME=native-check \
  KUBEMOOT_AGENT_DESCRIPTION="native image check" \
    "$binary" "${args[@]}" >"${work}/runner.log" 2>&1 &
  runner=$!

  wait_live "$runner" "${work}/runner.log"
  # The tools endpoint initializes the MCP client, which connects to the stub.
  tools="$(curl -sf --max-time 90 "http://localhost:${PORT}/tools")" || { cat "${work}/runner.log"; fail "the native binary did not answer /tools"; }
  # One chat completion against the stub's model endpoint, with the stub's tools offered.
  chat="$(curl -s --max-time 90 -H 'Content-Type: application/json' \
    -d '{"conversationId":"native-check","message":"Answer the native check."}' \
    "http://localhost:${PORT}/chat")" || chat=""
  kill "$runner" 2>/dev/null || true
  cat "${work}/runner.log"
  # What the stub saw: a connection the binary made shows as a request line here.
  echo "--- stub log"
  cat "${work}/stub.log"
  judge_log "${work}/runner.log"
  echo "tools: ${tools}"
  count="$(tool_count "$tools")"
  [ "$count" -eq "$WANT_TOOLS" ] || fail "the native binary listed ${count} MCP tools from the stub, want ${WANT_TOOLS}"
  echo "chat: ${chat}"
  judge_chat "$chat"
  echo "Native check passed: self-test ok, ${count} MCP tools listed from the stub server, one chat completion answered with ${CHAT_PROMPT_TOKENS} prompt tokens."
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
