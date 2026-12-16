#!/usr/bin/env bash
# Rule: lineage-written-by-the-door-only
# ADL: NEVER [lineage-written-by-the-door-only] the lineage of a peer call, the record of who called whom in a conversation, is written or read from anyone but the door
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the door and the packages that import the lineage package, judged by grep and awk.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init lineage-written-by-the-door-only "${1:-}"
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

# lineage-written-by-the-door-only/nothing-read: with no peers.go of the door in the tree nothing was checked, and the other cases are not judged.
if [ -z "${door_head}" ]; then
  arch_fail nothing-read "the tree holds no ${door_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# lineage-written-by-the-door-only/read-from-body: the door's peer code never reads the lineage, the caller or the person from the request.
hit="$(grep -E '\breq\.(Lineage|Chain|Depth|CallerCrew|CallerThread|Principal|Person|Owner|Identity)\b' <<<"${door}" | head -n 1 || true)"
if [ -n "${hit}" ]; then
  arch_fail read-from-body "the door takes what only its own records or the token may say from the body: ${hit}"
fi

# lineage-written-by-the-door-only/second-writer: outside the door and the lineage package, no file that imports the lineage package puts or erases.
importers="$(grep -F 'kubemoot/operator/pkg/lineage"' <<<"${code}" | cut -d: -f1 | sort -u \
  | grep -vE '^\./(discussion-gateway/|operator/pkg/lineage/)' || true)"
while IFS= read -r path; do
  [ -n "${path}" ] || continue
  hit="$(grep -F "${path}:" <<<"${code}" | grep -E '\.(Put|Erase)\(' | head -n 1 || true)"
  if [ -n "${hit}" ]; then
    arch_fail second-writer "a second writer of lineage records: ${hit}"
  fi
done <<<"${importers}"
arch_done
