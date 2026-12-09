#!/usr/bin/env bash
# tier: medium (about 12 s: starts the native check against a stub server)
# Tests for run-native-check.sh with a fake binary that logs a self-test result, serves
# /q/health/live, /tools and /chat (which, as the real binary does, queries the stub's retrieval
# source and calls its model endpoint), and can exit early, as chosen by FAKE_* variables.
# Usage: bash .github/scripts/test-run-native-check.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
script="${here}/run-native-check.sh"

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
port=$((20000 + RANDOM % 10000))
export NATIVE_CHECK_PORT="$port" NATIVE_CHECK_STUB_PORT=$((port + 1)) NATIVE_CHECK_START_SECONDS=5

# The fake binary. FAKE_SELFTEST: ok | failed | none. FAKE_COUNT: the tools count it reports.
# FAKE_EXIT: when set, exits at once with that status. FAKE_HANG: never answers.
# FAKE_CHAT: ok (the stub's answer and 84 input tokens, 42 from each model call) | fail (500, no body) | tokens (another count).
# FAKE_RAG: ok (searches the stub's source, the passage goes into the model call) | fail (logs a
# failed RAG query and searches nothing) | dropped (searches, but the model call lacks the passage).
# FAKE_TOOL: ok (sends the echo tool's result back to the model) | lost (sends no tool result).
cat > "${work}/fake-runner" <<'EOF2'
#!/usr/bin/env python3
import json, os, sys, time, urllib.request
from http.server import BaseHTTPRequestHandler, HTTPServer
if os.environ.get("FAKE_EXIT"):
    print("fatal: cannot start", flush=True)
    sys.exit(int(os.environ["FAKE_EXIT"]))
mode = os.environ.get("FAKE_SELFTEST", "ok")
if mode == "ok":
    print("NATIVE_SELFTEST_OK checks=12", flush=True)
elif mode == "failed":
    print("NATIVE_SELFTEST_FAILED yaml mapping: java.lang.NoClassDefFoundError", flush=True)
if os.environ.get("FAKE_HANG"):
    time.sleep(60)
def post(url, payload):
    req = urllib.request.Request(url, data=json.dumps(payload).encode(), headers={"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=10) as answer:
        return json.loads(answer.read() or b"{}")
def rag_then_model():
    rag = os.environ.get("FAKE_RAG", "ok")
    if rag == "fail":
        print("WARN Failed to query RAG source docs: McpTransportException: Failed to send message", flush=True)
        return
    called = post(os.environ["KUBEMOOT_RAG_SOURCES_0__MCP_ENDPOINT"], {"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                  "params": {"name": "docs_search", "arguments": {"query": "q", "top_k": 5}}})
    passage = called["result"]["structuredContent"]["passages"][0]["text"] if rag == "ok" else "none"
    messages = [{"role": "system", "content": passage}]
    tools = [{"type": "function", "function": {"name": "check__echo"}}]
    asked = post(os.environ["KUBEMOOT_MODEL_ENDPOINT"] + "/chat/completions", {"model": "m", "messages": messages, "tools": tools})
    call = asked["choices"][0]["message"]["tool_calls"][0]
    text = json.loads(call["function"]["arguments"])["text"] if os.environ.get("FAKE_TOOL", "ok") == "ok" else "lost"
    messages += [asked["choices"][0]["message"], {"role": "tool", "tool_call_id": call["id"], "content": text}]
    post(os.environ["KUBEMOOT_MODEL_ENDPOINT"] + "/chat/completions", {"model": "m", "messages": messages, "tools": tools})
class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_GET(self):
        body = b"{}" if self.path.startswith("/q/") else ('{"count":%s,"tools":[]}' % os.environ.get("FAKE_COUNT", "2")).encode()
        self.send_response(200); self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)
    def do_POST(self):
        self.rfile.read(int(self.headers.get("Content-Length") or 0))
        rag_then_model()
        mode = os.environ.get("FAKE_CHAT", "ok")
        status, body = (500, b"") if mode == "fail" else (200, ('{"response":"NATIVE_CHAT_OK","inputTokens":%d}' % (84 if mode == "ok" else 7)).encode())
        self.send_response(status); self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)
HTTPServer(("127.0.0.1", int(os.environ["QUARKUS_HTTP_PORT"])), H).serve_forever()
EOF2
chmod +x "${work}/fake-runner"

# run: prints the script's exit status; its output goes to run.log.
run() { bash "$script" "${work}/fake-runner" >"${work}/run.log" 2>&1 && echo 0 || echo $?; }

check "a binary with a passing self-test and two tools passes" 0 "$(run)"
check "the pass says what it checked" 1 "$(grep -c 'Native check passed: self-test ok, 2 MCP tools listed from the stub server, one RAG query answered, one MCP tool call made, one chat answered with 84 prompt tokens from 2 model calls' "${work}/run.log")"

export FAKE_RAG=fail
check "a failed RAG query fails the check" 1 "$(run)"
check "the failure quotes the binary's RAG failure" 1 "$(grep -c "RAG query failed: WARN Failed to query RAG source docs: McpTransportException" "${work}/run.log")"

export FAKE_RAG=dropped
check "a retrieved passage missing from the prompt fails the check" 1 "$(run)"
check "the failure names the passage" 1 "$(grep -c 'prompt does not carry the retrieved passage NATIVE_RAG_PASSAGE' "${work}/run.log")"
unset FAKE_RAG

export FAKE_TOOL=lost
check "a tool result that never reaches the model fails the check" 1 "$(run)"
check "the failure says the tool call failed" 1 "$(grep -c "echo tool.s result never reached the model" "${work}/run.log")"
unset FAKE_TOOL

export FAKE_CHAT=fail
check "a failed chat completion fails the check" 1 "$(run)"
check "the failure says the answer is missing" 1 "$(grep -c 'does not hold the model.s text NATIVE_CHAT_OK: no answer' "${work}/run.log")"

export FAKE_CHAT=tokens
check "a chat answer without the model's prompt tokens fails the check" 1 "$(run)"
check "the failure names the token counts" 1 "$(grep -c 'reports 7 input tokens, want the model.s usage.prompt_tokens 42 from each of 2 calls, 84' "${work}/run.log")"
unset FAKE_CHAT

export FAKE_SELFTEST=failed
check "a failed self-test fails the check" 1 "$(run)"
check "the failure shows the failing check" 1 "$(grep -c 'NATIVE_SELFTEST_FAILED yaml mapping' "${work}/run.log")"
check "the failure says what it means" 1 "$(grep -c 'the native self-test failed' "${work}/run.log")"

export FAKE_SELFTEST=none
check "a missing self-test result fails the check" 1 "$(run)"
check "the failure says the marker is missing" 1 "$(grep -c 'no NATIVE_SELFTEST_OK' "${work}/run.log")"

export FAKE_SELFTEST=ok FAKE_COUNT=0
check "no tools from the stub fails the check" 1 "$(run)"
check "the failure names the counts" 1 "$(grep -c 'listed 0 MCP tools from the stub, want 2' "${work}/run.log")"

export FAKE_COUNT=1
check "fewer tools than the stub serves fails the check" 1 "$(run)"
unset FAKE_COUNT

export FAKE_EXIT=3
check "a binary that exits during startup fails the check" 1 "$(run)"
check "the failure says it exited" 1 "$(grep -c 'exited during startup' "${work}/run.log")"
unset FAKE_EXIT

export FAKE_HANG=1
check "a binary that never answers fails after the wait" 1 "$(run)"
check "the failure names the wait" 1 "$(grep -c 'did not answer /q/health/live within 5s' "${work}/run.log")"
unset FAKE_HANG

check "no argument is a usage error" 1 "$(bash "$script" >"${work}/run.log" 2>&1 && echo 0 || echo $?)"
check "a missing binary is a usage error" 1 "$(bash "$script" "${work}/nope" >"${work}/run.log" 2>&1 && echo 0 || echo $?)"

if [ "$failures" -ne 0 ]; then
  echo "${failures} check(s) failed"
  exit 1
fi
echo "all checks passed"
