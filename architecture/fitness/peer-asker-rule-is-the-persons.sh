#!/usr/bin/env bash
# Rule: peer-asker-rule-is-the-persons
# ADL: NEVER [peer-asker-rule-is-the-persons] a peer call is judged by the calling crew's own account instead of the person the conversation belongs to
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the door, judged by grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init peer-asker-rule-is-the-persons "${1:-}"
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
door_head="$(file_text "${door_path}")"
door="$(door_text)"

# peer-asker-rule-is-the-persons/nothing-read: with no peers.go of the door in the tree nothing was checked, and the other cases are not judged.
if [ -z "${door_head}" ]; then
  arch_fail nothing-read "the tree holds no ${door_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# peer-asker-rule-is-the-persons/check-skipped: the door applies the admits function of a direct ask.
if ! has '\.admits\(' "${door}"; then
  arch_fail check-skipped "${door_path} never applies the callee's asker rule"
fi

# peer-asker-rule-is-the-persons/check-on-the-callers-account: admits takes the caller that personOf resolves, and nothing else.
if ! has 'caller, [a-z]+ := h\.personOf\(' "${door}"; then
  arch_fail check-on-the-callers-account "${door_path} never resolves the person with personOf"
fi
hit="$(grep -E '\.admits\(' <<<"${door}" | grep -vE '\.admits\([^,]+,[^,]+, caller\)' | head -n 1 || true)"
if [ -n "${hit}" ]; then
  arch_fail check-on-the-callers-account "the asker rule is applied to another caller than the person: ${hit}"
fi

# peer-asker-rule-is-the-persons/person-from-body: the door takes no person from the request body.
hit="$(grep -E '\breq\.(Person|Principal|Owner|Identity|Groups|Subject|User|Asker)\b' <<<"${door}" | head -n 1 || true)"
if [ -n "${hit}" ]; then
  arch_fail person-from-body "the door takes the person from the body: ${hit}"
fi
arch_done
