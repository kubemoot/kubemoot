#!/usr/bin/env bash
# Refuses a release candidate whose commit has no green full Staging run.
#
# Pull requests and pushes to main run only the short tests. Everything else (medium and long
# tests, the envtest suite, fuzz, CodeQL for every language, SonarQube and the crew smoke) runs
# in the Staging workflow (staging.yaml), which records its verdict on the commit as the commit
# status "staging". A Staging run that selected only part of the checks records "staging/partial"
# and never "staging", so a subset can never satisfy this check. Publish Release calls this
# with the candidate's commit: a public release is never cut from a commit the full suite has
# not passed. A missing, failed or pending status refuses with the cause: run Staging for the
# commit (or wait for it), then publish again. The newest "staging" status counts, so a re-run
# that passed after a flaky failure satisfies it.
#
# Usage: require-staging.sh SHA
# Environment: GH_TOKEN (statuses: read); GH_REPO or GITHUB_REPOSITORY (OWNER/REPO);
# GITHUB_API_URL (default https://api.github.com). Uses curl, not the gh CLI, which the
# self-hosted runners do not carry.
# Exit status: 0 green, 1 refused, 2 the statuses could not be read (fail closed), 64 usage.
# Tested by test-require-staging.sh.
set -euo pipefail

sha="${1:-}"
if ! [[ "$sha" =~ ^[0-9a-f]{40}$ ]]; then
  echo "usage: require-staging.sh SHA (40 hex characters)" >&2
  exit 64
fi
repo="${GH_REPO:-${GITHUB_REPOSITORY:-}}"
[ -n "$repo" ] || { echo "require-staging: GH_REPO or GITHUB_REPOSITORY must name the repository" >&2; exit 64; }

[ -n "${GH_TOKEN:-}" ] || { echo "require-staging: GH_TOKEN must be set" >&2; exit 64; }
# The newest statuses come first, so the first page of 100 holds the newest "staging".
statuses="$(curl -fsS --retry 3 --retry-all-errors \
  -H "Authorization: Bearer ${GH_TOKEN}" -H "Accept: application/vnd.github+json" \
  "${GITHUB_API_URL:-https://api.github.com}/repos/${repo}/commits/${sha}/statuses?per_page=100")" || {
  echo "::error::The statuses of ${sha} could not be read; refusing to publish" >&2
  exit 2
}
# The API lists newest first; keep the newest status of the context "staging".
latest="$(jq -c '[.[] | select(.context == "staging")] | first // empty' <<<"$statuses")" || {
  echo "::error::The statuses of ${sha} could not be parsed; refusing to publish" >&2
  exit 2
}
if [ -z "$latest" ]; then
  echo "::error::No full Staging run is recorded for ${sha}. Run the Staging workflow (Actions tab, Run workflow, every check selected) for this commit and wait for it to pass, then publish again."
  exit 1
fi
state="$(jq -r '.state' <<<"$latest")"
url="$(jq -r '.target_url // ""' <<<"$latest")"
case "$state" in
  success) echo "Staging is green for ${sha}: ${url}" ;;
  pending) echo "::error::Staging for ${sha} is still running: ${url}. Wait for it to pass, then publish again."; exit 1 ;;
  *) echo "::error::Staging for ${sha} ended ${state}: ${url}. Fix it and run Staging again (all checks) before publishing."; exit 1 ;;
esac
