#!/usr/bin/env bash
# Rule: bus-no-broad-grant
# ADL: NEVER [bus-no-broad-grant] a NATS profile grants $JS.API.>, _INBOX.>, $SYS.>, a bare > or a bare *
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init bus-no-broad-grant "${1:-}"
golden=operator/pkg/mesh/testdata/profiles.golden.json
if [ ! -s "${golden}" ]; then
  arch_fail "${golden} is missing or empty, so no profile can be checked"
else
  bad="$(jq -r 'to_entries[] | .key as $c | .value | ((.publish // [])[], (.subscribe // [])[]) | select(. == ">" or . == "*" or . == "$JS.API.>" or . == "_INBOX.>" or . == "$SYS.>" or . == "$JS.>") | "\($c): \(.)"' "${golden}")" ||
    arch_fail "${golden} is not readable JSON"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "profile grants a broad subject, ${line}"
  done <<<"${bad:-}"
fi
arch_done
