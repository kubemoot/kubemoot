#!/usr/bin/env bash
# Decides what the Staging workflow records on the commit it ran against.
#
# A full run (every check selected) records the context "staging", the one Publish Release
# requires (require-staging.sh); it is green only when every job succeeded, so a check that
# was skipped, cancelled or failed is not a pass. A run of only some checks records
# "staging/partial" and never "staging": a subset tells people what passed, and can never
# satisfy the release gate.
#
# Usage: staging-verdict.sh FULL NEEDS_JSON
#   FULL        true when every check was selected, else false
#   NEEDS_JSON  the workflow's toJSON(needs): {"job": {"result": "success|failure|cancelled|skipped"}}
# Output, three lines: state (success|failure), context, description (at most 140 characters).
# Tested by test-staging-verdict.sh.
set -euo pipefail

full="${1:-}"
needs="${2:-}"
case "$full" in true | false) ;; *) echo "usage: staging-verdict.sh true|false NEEDS_JSON" >&2; exit 64 ;; esac
jq -e 'type == "object"' >/dev/null 2>&1 <<<"$needs" || { echo "usage: staging-verdict.sh true|false NEEDS_JSON" >&2; exit 64; }

failed="$(jq -r '[to_entries[] | select(.value.result == "failure" or .value.result == "cancelled") | .key] | join(", ")' <<<"$needs")"
passed="$(jq -r '[to_entries[] | select(.value.result == "success") | .key] | join(", ")' <<<"$needs")"
skipped="$(jq -r '[to_entries[] | select(.value.result == "skipped") | .key] | join(", ")' <<<"$needs")"

state=success
desc="passed: ${passed}"
if [ -n "$failed" ]; then
  state=failure
  desc="failed: ${failed}"
elif [ "$full" = true ] && [ -n "$skipped" ]; then
  state=failure
  desc="a full run skipped: ${skipped}"
elif [ -z "$passed" ]; then
  state=failure
  desc="nothing ran"
fi

context=staging
[ "$full" = true ] || context=staging/partial
echo "$state"
echo "$context"
printf '%s\n' "${desc:0:140}"
