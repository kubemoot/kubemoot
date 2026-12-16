#!/usr/bin/env bash
# Rule: peer-limits-by-lineage-not-timers
# ADL: NEVER [peer-limits-by-lineage-not-timers] a peer call is limited or ended by a clock: the depth, a repeat of a crew and the number of calls of a thread are decided by the lineage records, and a call lives as long as the caller's thread
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the lineage and policy packages and the door, judged by grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init peer-limits-by-lineage-not-timers "${1:-}"
code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# file_text <path>: the production lines of one file with the path and line number cut off.
file_text() { grep -F "./$1:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true; }

# body_of <text> <func-regex>: the lines of the functions whose declaration matches, up to the next function.
body_of() { RE="$2" awk '/^func / { on = ($0 ~ ENVIRON["RE"]) } on { print }' <<<"$1"; }

# has <pattern> <text>: succeeds when a line of the text matches the extended pattern (counted, never piped into a quiet grep).
has() { [ "$(grep -cE "$1" <<<"$2" || true)" -gt 0 ]; }

call_path='discussion-gateway/internal/api/peers_call.go'
call="$(file_text "${call_path}")"

# peer-limits-by-lineage-not-timers/nothing-read: with no peers_call.go of the door in the tree nothing was checked, and the other cases are not judged.
if [ -z "${call}" ]; then
  arch_fail nothing-read "the tree holds no ${call_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# peer-limits-by-lineage-not-timers/clock-in-the-check: the lineage package, the policy package and peers_call.go import no time package.
hit="$(grep -E '^\./(operator/pkg/lineage/|operator/pkg/peerpolicy/|discussion-gateway/internal/api/peers_call\.go:)' <<<"${code}" | grep -E '"time"' | head -n 1 || true)"
if [ -n "${hit}" ]; then
  arch_fail clock-in-the-check "a limit of the lineage reads a clock: ${hit}"
fi

# peer-limits-by-lineage-not-timers/timer-ends-a-call: the door's peer files sleep on or wait for no timer.
hit="$(grep -E '^\./discussion-gateway/internal/api/peers[a-z_]*\.go:' <<<"${code}" | grep -E '\btime\.(Sleep|After|AfterFunc|NewTimer|NewTicker|Tick)\(' | head -n 1 || true)"
if [ -n "${hit}" ]; then
  arch_fail timer-ends-a-call "a peer call waits on a timer: ${hit}"
fi

# peer-limits-by-lineage-not-timers/window-in-policy: the policy type and the Moot's peers section carry no field for a window, timeout, duration, deadline or seconds.
hit="$(grep -E '^\./(operator/pkg/peerpolicy/peerpolicy\.go|operator/api/v1alpha1/moot_peers_types\.go):' <<<"${code}" \
  | grep -E ':[[:space:]]*[A-Z][A-Za-z]*(Window|Timeout|Duration|Deadline|Seconds)[A-Za-z]*[[:space:]]' | head -n 1 || true)"
if [ -n "${hit}" ]; then
  arch_fail window-in-policy "the peer policy has a field for a clock: ${hit}"
fi
arch_done
