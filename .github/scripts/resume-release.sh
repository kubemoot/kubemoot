#!/usr/bin/env bash
# Checks that an earlier Publish Release run can be resumed: the run published a final
# (its publish and attest jobs succeeded and the final tag exists) and the GitHub Release or
# the client dispatch after it did not finish. The resume job of Publish Release runs this
# before anything else of a resume; the release job then takes the run's release files and
# provenance and runs the scripts of main, so a fix to a release script lands.
#
# Refuses, with the cause, unless all of these hold:
#   - RUN_ID is a Publish Release run of this repository (workflow
#     .github/workflows/publish-release.yaml), started by a dispatch on main, and finished
#   - its publish job, every attest job and its quickstart succeeded (a dry run skips attest
#     and quickstart, so a dry run is refused here; a failed quickstart is fixed forward)
#   - its artifacts release-files and provenance-* still exist (they are kept 30 days)
#   - the final tag named first in release-files/releases.tsv (operator-chart-vX.Y.Z) exists
#     on the remote
# It prints the chart version and writes it to $GITHUB_OUTPUT as chart_version.
#
# Usage: resume-release.sh RUN_ID
# Environment: GH_TOKEN (contents: read, actions: read); GH_REPO or GITHUB_REPOSITORY
# (OWNER/REPO); GITHUB_API_URL (default https://api.github.com); GITHUB_OUTPUT (optional).
# Uses curl, not the gh CLI, like require-staging.sh.
# Exit status: 0 resumable, 1 refused, 2 the API could not be read (fail closed), 64 usage.
# Tested by test-resume-release.sh.
set -euo pipefail

workflow=".github/workflows/publish-release.yaml"
run_id="${1:-}"
if ! [[ "$run_id" =~ ^[0-9]+$ ]]; then
  echo "usage: resume-release.sh RUN_ID (the numeric id of an earlier Publish Release run)" >&2
  exit 64
fi
repo="${GH_REPO:-${GITHUB_REPOSITORY:-}}"
[ -n "$repo" ] || { echo "resume-release: GH_REPO or GITHUB_REPOSITORY must name the repository" >&2; exit 64; }
[ -n "${GH_TOKEN:-}" ] || { echo "resume-release: GH_TOKEN must be set" >&2; exit 64; }
api="${GITHUB_API_URL:-https://api.github.com}/repos/${repo}"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

refuse() { echo "::error title=Cannot resume run ${run_id}::$*"; exit 1; }
unreadable() { echo "::error title=Cannot resume run ${run_id}::$* The GitHub API could not be read; refusing to resume."; exit 2; }

# get URL: the JSON body, or a failure.
get() {
  curl -fsS --retry 3 --retry-all-errors \
    -H "Authorization: Bearer ${GH_TOKEN}" -H "Accept: application/vnd.github+json" "$1"
}

code="$(curl -sS --retry 3 --retry-all-errors -o "${work}/run.json" -w '%{http_code}' \
  -H "Authorization: Bearer ${GH_TOKEN}" -H "Accept: application/vnd.github+json" \
  "${api}/actions/runs/${run_id}")" || unreadable "Run ${run_id} could not be read."
case "$code" in
  200) run="$(cat "${work}/run.json")" ;;
  404) refuse "Run ${run_id} does not exist in ${repo} (check the run id; it must be a run of this repository)." ;;
  *) unreadable "The lookup of run ${run_id} answered ${code}." ;;
esac

# The run's own facts, read once.
run_path="$(jq -r '.path // ""' <<<"$run")"
run_path="${run_path%%@*}"
[ "$run_path" = "$workflow" ] || refuse "Run ${run_id} is not a Publish Release run (workflow '${run_path}')."
[ "$(jq -r '.repository.full_name // ""' <<<"$run")" = "$repo" ] \
  || refuse "Run ${run_id} belongs to another repository."
[ "$(jq -r '.event // ""' <<<"$run")" = workflow_dispatch ] \
  || refuse "Run ${run_id} was not started by a dispatch."
[ "$(jq -r '.head_branch // ""' <<<"$run")" = main ] \
  || refuse "Run ${run_id} did not run on main (refs/heads/$(jq -r '.head_branch // ""' <<<"$run")); only a run on main published."
[ "$(jq -r '.status // ""' <<<"$run")" = completed ] \
  || refuse "Run ${run_id} has not finished (status $(jq -r '.status // ""' <<<"$run")). Wait for it, then resume."

jobs="$(get "${api}/actions/runs/${run_id}/jobs?per_page=100&filter=latest")" \
  || unreadable "The jobs of run ${run_id} could not be read."
publish="$(jq -r '[.jobs[] | select(.name == "publish")] | first | .conclusion // "none"' <<<"$jobs")"
[ "$publish" = success ] \
  || refuse "The publish job of run ${run_id} did not succeed (${publish}), so there is no published final to resume. A dry run never publishes."
attest="$(jq -r '[.jobs[] | select(.name | startswith("attest")) | .conclusion] | if length == 0 then "none" elif all(. == "success") then "success" else "failed" end' <<<"$jobs")"
[ "$attest" = success ] \
  || refuse "The attest jobs of run ${run_id} did not all succeed (${attest}). A dry run skips them. Fix the attestation with Re-run failed jobs on that run first."

# The reusable quickstart workflow also holds jobs a release skips (manifests runs only on
# a pull request or push): a skipped job is not a verdict, so only the jobs that ran count.
quickstart="$(jq -r '[.jobs[] | select(.name | startswith("quickstart /")) | .conclusion | select(. != "skipped")] | if length == 0 then "none" elif all(. == "success") then "success" else "failed" end' <<<"$jobs")"
[ "$quickstart" = success ] \
  || refuse "The quickstart of run ${run_id} did not succeed (${quickstart}). A release that fails the quickstart is fixed forward with the next candidate, not resumed."

artifacts="$(get "${api}/actions/runs/${run_id}/artifacts?per_page=100")" \
  || unreadable "The artifacts of run ${run_id} could not be read."
release_files="$(jq -r '[.artifacts[] | select(.name == "release-files" and (.expired | not))] | first | .archive_download_url // ""' <<<"$artifacts")"
[ -n "$release_files" ] \
  || refuse "The release-files artifact of run ${run_id} is missing or expired (artifacts are kept 30 days). Finish the release by hand from the tagged source."
provenance="$(jq -r '[.artifacts[] | select((.name | startswith("provenance-")) and (.expired | not))] | length' <<<"$artifacts")"
[ "$provenance" -gt 0 ] \
  || refuse "The provenance-* artifacts of run ${run_id} are missing or expired (artifacts are kept 30 days). Finish the release by hand from the tagged source."

curl -fsSL --retry 3 --retry-all-errors -H "Authorization: Bearer ${GH_TOKEN}" \
  -H "Accept: application/vnd.github+json" -o "${work}/release-files.zip" "$release_files" \
  || unreadable "The release-files artifact of run ${run_id} could not be downloaded."
unzip -p "${work}/release-files.zip" releases.tsv > "${work}/releases.tsv" 2>/dev/null \
  || refuse "The release-files artifact of run ${run_id} holds no releases.tsv."
tag="$(head -n 1 "${work}/releases.tsv" | cut -f1)"
[[ "$tag" =~ ^operator-chart-v([0-9]+\.[0-9]+\.[0-9]+)$ ]] \
  || refuse "The first release of run ${run_id} is '${tag}', not an operator-chart-vX.Y.Z tag."
version="${BASH_REMATCH[1]}"

code="$(curl -sS --retry 3 --retry-all-errors -o /dev/null -w '%{http_code}' \
  -H "Authorization: Bearer ${GH_TOKEN}" -H "Accept: application/vnd.github+json" \
  "${api}/git/ref/tags/${tag}")" || unreadable "The tag ${tag} could not be looked up."
case "$code" in
  200) ;;
  404) refuse "The tag ${tag} does not exist on the remote, so run ${run_id} published nothing to resume." ;;
  *) unreadable "The tag ${tag} lookup answered ${code}." ;;
esac

echo "Run ${run_id} can be resumed: ${tag} is published and tagged; its GitHub Release and the dispatch after it are not."
echo "chart_version=${version}"
if [ -n "${GITHUB_OUTPUT:-}" ]; then echo "chart_version=${version}" >> "$GITHUB_OUTPUT"; fi
