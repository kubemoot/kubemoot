#!/usr/bin/env bash
# Records a release check on a commit as a commit status, the way the Staging workflow records
# "staging" (gh api repos/OWNER/REPO/statuses/SHA). The release preflight reads these:
# release/dry-run (a Publish Release dry run) and release/rehearsal (the released-path
# rehearsal), both on the candidate's commit.
#
# Usage: record-release-status.sh SHA CONTEXT NEEDS_JSON
#   NEEDS_JSON  toJSON(needs) of the calling job: {"job": {"result": "success|failure|..."}}.
#               The state is success only when it names at least one job and every job succeeded;
#               a failed, cancelled or skipped job is a failure, never a pass.
# Environment: GH_TOKEN (statuses: write, the job's own GITHUB_TOKEN); GH_REPO or GITHUB_REPOSITORY;
# RUN_URL (the status's target_url).
# Exit: 0 recorded success, 1 recorded failure (or could not record), 64 usage.
# Tested by test-record-release-status.sh.
set -euo pipefail

usage() { echo "usage: record-release-status.sh SHA CONTEXT NEEDS_JSON" >&2; exit 64; }

sha="${1:-}" context="${2:-}" needs="${3:-}"
[[ "$sha" =~ ^[0-9a-f]{40}$ ]] || usage
case "$context" in release/dry-run | release/rehearsal) ;; *) usage ;; esac
jq -e 'type == "object"' >/dev/null 2>&1 <<<"$needs" || usage
repo="${GH_REPO:-${GITHUB_REPOSITORY:-}}"
[ -n "$repo" ] || usage

not_passed="$(jq -r '[to_entries[] | select(.value.result != "success") | .key + " " + .value.result] | join(", ")' <<<"$needs")"
count="$(jq 'length' <<<"$needs")"
state=success
description="passed"
if [ "$count" -eq 0 ]; then
  state=failure description="nothing ran"
elif [ -n "$not_passed" ]; then
  state=failure description="not passed: ${not_passed}"
fi

gh api "repos/${repo}/statuses/${sha}" \
  -f state="$state" -f context="$context" -f description="${description:0:140}" -f target_url="${RUN_URL:-}" >/dev/null
echo "Recorded ${context} ${state} on ${sha}: ${description}"
[ "$state" = success ]
