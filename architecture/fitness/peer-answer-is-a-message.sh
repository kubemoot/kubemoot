#!/usr/bin/env bash
# Rule: peer-answer-is-a-message
# ADL: NEVER [peer-answer-is-a-message] a peer call ends without a message in the caller's thread, or its answer counts as a signal of the discussion
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the door and the agent runtime, judged by grep and awk.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init peer-answer-is-a-message "${1:-}"
code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# file_text <path>: the production lines of one file with the path and line number cut off.
file_text() { grep -F "./$1:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true; }

# door_text: the production lines of every peers file of the door, with the path and line number cut off.
door_text() { grep -E '^\./discussion-gateway/internal/api/peers[a-z_]*\.go:' <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true; }

# body_of <text> <func-regex>: the lines of the functions whose declaration matches, up to the next function.
body_of() { RE="$2" awk '/^func / { on = ($0 ~ ENVIRON["RE"]) } on { print }' <<<"$1"; }

# has <pattern> <text>: succeeds when a line of the text matches the extended pattern (counted, never piped into a quiet grep).
has() { [ "$(grep -cE "$1" <<<"$2" || true)" -gt 0 ]; }

door_path='discussion-gateway/internal/api/peers.go'
call_path='discussion-gateway/internal/api/peers_call.go'
follow_path='discussion-gateway/internal/api/peers_follow.go'
java_path='agent-runtime/src/main/java/ai/kubemoot/agent/nats/DiscussionOrchestrator.java'
door_head="$(file_text "${door_path}")"
door="$(door_text)"

# peer-answer-is-a-message/nothing-read: with no peers.go of the door in the tree nothing was checked, and the other cases are not judged.
if [ -z "${door_head}" ]; then
  arch_fail nothing-read "the tree holds no ${door_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# peer-answer-is-a-message/refusal-swallowed: a refusal, and the end of a call, each publish a peer_answer into the caller's thread.
if ! has '\.answerCaller\(' "$(body_of "${door}" 'answerPeerRefusal\(')"; then
  arch_fail refusal-swallowed "answerPeerRefusal in ${door_path} does not answer the caller's thread"
fi
if ! has '\.answerCaller\(' "$(file_text "${call_path}")"; then
  arch_fail refusal-swallowed "${call_path} never answers the caller's thread when a call ends"
fi
if ! has 'MessageType:[[:space:]]*msgPeerAnswer' "$(file_text "${follow_path}")"; then
  arch_fail refusal-swallowed "${follow_path} does not publish the answer as a peer_answer message"
fi

# peer-answer-is-a-message/answer-is-a-signal: the agent runtime returns early for a peer_answer, as it does for a notice.
java="$(file_text "${java_path}")"
if ! has '\breturn\b' "$(grep -A2 -E 'MSG_PEER_ANSWER\.equals\(messageType\)' <<<"${java}" || true)"; then
  arch_fail answer-is-a-signal "${java_path} does not return early for a peer_answer"
fi
arch_done
