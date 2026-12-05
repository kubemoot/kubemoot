#!/usr/bin/env bash
# Tests the helpers of the Grok Build end to end test (test/e2e/lib-grok-build.sh), which need no cluster
# and no Grok Build: its stream assertions against streams recorded from a real grok 1.0.104 run
# (test/e2e/fixtures/grok-build), its config file, and its checksum check. The end to end test itself
# is long tier and runs only in Staging.
# Usage: bash .github/scripts/test-grok-build-e2e.sh   (exit 0 = all passed)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
e2e="${here}/../../test/e2e"
fx="${e2e}/fixtures/grok-build"
# shellcheck source=test/e2e/lib-grok-build.sh
source "${e2e}/lib-grok-build.sh"
failures=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi; }
# verdict FIXTURE CREW: "pass" or "fail: <the first problem>".
verdict() { local out f="$1"; case "$f" in /*) ;; *) f="${fx}/${f}" ;; esac; if out="$(grok_stream_check "$f" "$2")"; then echo pass; else echo "fail: $(head -n 1 <<<"$out")"; fi; }

check "a settled ticket with an answer naming the crew passes" pass "$(verdict settled.jsonl demo-crew)"
check "the crew name is matched without regard to case" pass "$(verdict settled.jsonl DEMO-CREW)"
check "no liaison call is a failure that says the liaison was not reached" \
  "fail: grok-build: no liaison tool call finished: Grok Build did not reach the liaison, or never called its tools" "$(verdict no-liaison-calls.jsonl demo-crew)"
check "never calling get_answer fails" \
  "fail: grok-build: get_answer was never called, and ask did not return a settled answer (status answered with an answer)" "$(verdict no-get-answer.jsonl demo-crew)"
check "a last poll that is still pending fails" \
  "fail: grok-build: the last get_answer did not report answered: get_answer ok pending" "$(verdict last-poll-pending.jsonl demo-crew)"
check "an answer that does not name the crew fails" \
  "fail: grok-build: the final answer does not name the crew 'demo-crew'" "$(verdict answer-without-crew.jsonl demo-crew)"
check "an empty answer fails" "fail: grok-build: the final answer is empty" "$(verdict empty-answer.jsonl demo-crew)"
check "an error event fails" 'fail: grok-build: the stream holds an error event: "Not signed in"' "$(verdict error-event.jsonl demo-crew)"
check "an empty stream fails" "fail: grok-build: the stream is empty: Grok Build produced no output" "$(verdict /dev/null x)"

# ask_as STATUS_JSON FIXTURE: a copy of a recorded stream whose ask result is STATUS_JSON.
ask_as() { jq -c --arg o "$1" 'if (.rawOutput.tool_name? == "ask") then .rawOutput.output.OkayOutput = $o else . end' "${fx}/$2"; }
tmp="$(mktemp)"
# An ask that returns the settled answer inside its own wait leaves nothing to poll.
ask_as '{"status": "answered", "answer": "The demo-crew says 42."}' no-get-answer.jsonl >"$tmp"
check "an ask that holds the settled answer needs no get_answer" pass "$(verdict "$tmp" demo-crew)"
# A progress message is not an answer, whatever it says: only the status and the answer field count.
ask_as '{"status": "pending", "ticket": "t1", "hint": "Your answer is ready soon, still working on it"}' no-get-answer.jsonl >"$tmp"
check "an ask that returned progress and no later get_answer fails" \
  "fail: grok-build: get_answer was never called, and ask did not return a settled answer (status answered with an answer)" "$(verdict "$tmp" demo-crew)"
ask_as '{"status": "pending", "ticket": "t1", "answer": "Still working on it", "contributions": 2}' no-get-answer.jsonl >"$tmp"
check "progress text in an answer field of a pending ask does not count" \
  "fail: grok-build: get_answer was never called, and ask did not return a settled answer (status answered with an answer)" "$(verdict "$tmp" demo-crew)"
ask_as '{"status": "answered", "answer": ""}' no-get-answer.jsonl >"$tmp"
check "an answered ask with no answer does not count" \
  "fail: grok-build: get_answer was never called, and ask did not return a settled answer (status answered with an answer)" "$(verdict "$tmp" demo-crew)"
ask_as '{"status": "pending", "ticket": "t1", "hint": "still working"}' settled.jsonl >"$tmp"
check "a progress ask followed by a settled get_answer passes" pass "$(verdict "$tmp" demo-crew)"
# A get_answer that says answered with no answer is not settled either.
jq -c 'if (.rawOutput.tool_name? == "get_answer") then .rawOutput.output.OkayOutput |= (fromjson | if .status == "answered" then .answer = "" else . end | tojson) else . end' "${fx}/settled.jsonl" >"$tmp"
check "a get_answer that is answered with no answer fails" \
  "fail: grok-build: the last get_answer did not report answered: get_answer ok answered-empty" "$(verdict "$tmp" demo-crew)"
rm -f "$tmp"

# The config: every call to xAI is off, the model is the cluster's, and no key but the placeholder exists.
home="$(mktemp -d)"
grok_write_config "${home}/h" "http://vllm.vllm:8000/v1" "some-model"
cfg="${home}/h/config.toml"
for want in 'base_url = "http://vllm.vllm:8000/v1"' 'model = "some-model"' 'telemetry = false' 'feedback = false' 'remote_fetch = false' 'auto_update = false' 'mixpanel_enabled = false' 'trace_upload = false'; do
  check "config has: ${want}" 1 "$(grep -cxF -- "$want" "$cfg")"
done
check "config holds no xAI endpoint" 0 "$(grep -c 'x\.ai\|grok\.com' "$cfg" || true)"

# The checksum: the right file passes, a changed one does not, a missing one does not.
printf 'pinned' >"${home}/bin"
sum="$(sha256sum "${home}/bin" | awk '{print $1}')"
grok_checksum_ok "${home}/bin" "$sum" && r=pass || r=fail
check "a file with the pinned checksum passes" pass "$r"
printf 'tampered' >"${home}/bin"
grok_checksum_ok "${home}/bin" "$sum" && r=pass || r=fail
check "a changed file fails" fail "$r"
grok_checksum_ok "${home}/absent" "$sum" && r=pass || r=fail
check "a missing file fails" fail "$r"
# grok_fetch never leaves a file that does not match where it could be run: with the download
# unreachable (curl stubbed to fail) it fails and removes what it found.
printf 'tampered' >"${home}/bin"
# shellcheck disable=SC2329  # grok_fetch calls it
curl() { return 22; }
grok_fetch 0.0.0 "$sum" "${home}/bin" 2>/dev/null && r=pass || r=fail
unset -f curl
check "a failed fetch fails" fail "$r"
check "a failed fetch leaves no unverified binary" absent "$([ -e "${home}/bin" ] && echo present || echo absent)"
check "the pinned checksum is a sha256" 64 "${#GROK_PINNED_SHA256}"
rm -rf "$home"

# The gate: a missing secret skips with a notice and a step summary, never a failure.
gate="${e2e}/grok-build-gate.sh"
g="$(mktemp -d)"
LIAISON_TOKEN="" GITHUB_OUTPUT="${g}/out" GITHUB_STEP_SUMMARY="${g}/sum" bash "$gate" >"${g}/stdout"; rc=$?
check "a missing secret exits 0" 0 "$rc"
check "a missing secret sets run=false" "run=false" "$(cat "${g}/out")"
check "a missing secret prints a notice naming the secret" 1 "$(grep -c '^::notice title=Grok Build end-to-end skipped::.*GROK_E2E_LIAISON_TOKEN.*did not run\|^::notice title=Grok Build end-to-end skipped::.*did not run.*GROK_E2E_LIAISON_TOKEN' "${g}/stdout")"
check "a missing secret writes the step summary" 1 "$(grep -c 'GROK_E2E_LIAISON_TOKEN' "${g}/sum")"
check "the summary says it skipped and names kubemoot/infra" 2 "$(grep -c 'skipped\|kubemoot/infra' "${g}/sum")"
LIAISON_TOKEN="t" GITHUB_OUTPUT="${g}/out2" GITHUB_STEP_SUMMARY="${g}/sum2" bash "$gate" >"${g}/stdout2"; rc=$?
check "a present secret exits 0" 0 "$rc"
check "a present secret sets run=true" "run=true" "$(cat "${g}/out2")"
check "a present secret prints no notice and writes no summary" 0 "$(cat "${g}/stdout2" "${g}/sum2" 2>/dev/null | wc -c)"
rm -rf "$g"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
