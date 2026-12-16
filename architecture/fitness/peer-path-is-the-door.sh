#!/usr/bin/env bash
# Rule: peer-path-is-the-door
# ADL: NEVER [peer-path-is-the-door] a crew reaches another crew by any path but the Moot's door, such as a NATS subject for peers, or a request subject in a crew's own grant
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the NATS permission profiles of operator/pkg/mesh, judged by awk and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init peer-path-is-the-door "${1:-}"
code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# file_text <path>: the production lines of one file with the path and line number cut off.
file_text() { grep -F "./$1:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true; }

# body_of <text> <func-regex>: the lines of the functions whose declaration matches, up to the next function.
body_of() { RE="$2" awk '/^func / { on = ($0 ~ ENVIRON["RE"]) } on { print }' <<<"$1"; }

# has <pattern> <text>: succeeds when a line of the text matches the extended pattern (counted, never piped into a quiet grep).
has() { [ "$(grep -cE "$1" <<<"$2" || true)" -gt 0 ]; }

perm_path='operator/pkg/mesh/permissions.go'
perms="$(file_text "${perm_path}")"

# peer-path-is-the-door/nothing-read: with no permissions.go in the tree nothing was checked, and the other cases are not judged.
if [ -z "${perms}" ]; then
  arch_fail nothing-read "the tree holds no ${perm_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# peer-path-is-the-door/peer-subject: no profile of operator/pkg/mesh names a subject for peers.
hit="$(grep -F './operator/pkg/mesh/' <<<"${code}" | grep -iE 'peer' | head -n 1 || true)"
if [ -n "${hit}" ]; then
  arch_fail peer-subject "a permission profile names a subject for peers: ${hit}"
fi

# peer-path-is-the-door/request-subject-granted: the agents', the coordinator's and the sidecar's grants never name RequestSubject.
grants="$(body_of "${perms}" '^func \(i Identity\) (agentPermissions|coordinatorGrants|sidecarPermissions)\(')"
hit="$(grep -E 'RequestSubject' <<<"${grants}" | head -n 1 || true)"
if [ -n "${hit}" ]; then
  arch_fail request-subject-granted "a crew's own grant names the request subject only the door publishes to: ${hit}"
fi
arch_done
