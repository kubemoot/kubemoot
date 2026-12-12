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
#     and quickstart, so a dry run is refused here), or QUICKSTART_RUN names a Quickstart run
#     that proves the published chart installs: a dispatched run of quickstart.yaml of this
#     repository whose code is a commit on main (a fork or a pull request can carry a branch named
#     main and its own copy of the workflow), concluded success, created after RUN_ID, that kept
#     exactly one verdict artifact (quickstart-verdict-*, 7 days; the proof run is a single quickstart,
#     repeat 1, since the run's record does not state the copy count reliably) every line of which
#     says PASS for "chart X.Y.Z", the published version. The verdict's subject is what the run
#     itself recorded it tested, which its inputs and artifact names (empty means the latest) do not give.
#     Without it a failed quickstart is fixed forward with the next candidate
#   - its artifacts release-files and provenance-* still exist (they are kept 30 days)
#   - the final tag named first in release-files/releases.tsv (operator-chart-vX.Y.Z) exists
#     on the remote
# It prints the chart version and writes it to $GITHUB_OUTPUT as chart_version.
#
# Usage: resume-release.sh RUN_ID [QUICKSTART_RUN]   (QUICKSTART_RUN is ignored when the run's own
# quickstart succeeded)
# Environment: GH_TOKEN (contents: read, actions: read); GH_REPO or GITHUB_REPOSITORY
# (OWNER/REPO); GITHUB_API_URL (default https://api.github.com); GITHUB_OUTPUT (optional).
# Uses curl, not the gh CLI, like require-staging.sh.
# Exit status: 0 resumable, 1 refused, 2 the API could not be read (fail closed), 64 usage.
# Tested by test-resume-release.sh.
set -euo pipefail

workflow=".github/workflows/publish-release.yaml"
run_id="${1:-}"
quickstart_run="${2:-}"
if ! [[ "$run_id" =~ ^[0-9]+$ ]] || ! [[ "$quickstart_run" =~ ^[0-9]*$ ]]; then
  echo "usage: resume-release.sh RUN_ID [QUICKSTART_RUN] (numeric ids of an earlier Publish Release run and of a Quickstart run)" >&2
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

quickstart_workflow=".github/workflows/quickstart.yaml"
verdict_prefix="quickstart-verdict-"

# download URL FILE: the artifact at URL, or an unreadable API.
download() {
  curl -fsSL --retry 3 --retry-all-errors -H "Authorization: Bearer ${GH_TOKEN}" \
    -H "Accept: application/vnd.github+json" -o "$2" "$1"
}

# json_field JSON FIELD: the string at the jq path FIELD, empty when absent.
json_field() { jq -r "${2} // \"\"" <<<"$1"; }

# quickstart_run_source: refuse unless the Quickstart run is a dispatch of quickstart.yaml of this
# repository, from a commit on main. A pull request or a fork can carry a branch named main and its own
# copy of the workflow, which could record any verdict; a dispatch of main's own file cannot.
quickstart_run_source() {
  local qpath sha status
  qpath="$(json_field "$qrun" .path)"
  qpath="${qpath%%@*}"
  [ "$qpath" = "$quickstart_workflow" ] \
    || refuse "Run ${quickstart_run} is not a Quickstart run (workflow '${qpath}')."
  [ "$(json_field "$qrun" .repository.full_name)" = "$repo" ] \
    || refuse "Run ${quickstart_run} belongs to another repository."
  [ "$(json_field "$qrun" .event)" = workflow_dispatch ] \
    || refuse "Run ${quickstart_run} was not started by a dispatch (event $(json_field "$qrun" .event)); a proof run is dispatched on main."
  [ "$(json_field "$qrun" .head_repository.full_name)" = "$repo" ] \
    || refuse "Run ${quickstart_run} ran the code of another repository (a fork)."
  [ "$(json_field "$qrun" .head_branch)" = main ] \
    || refuse "Run ${quickstart_run} did not run on main, so its scripts are not reviewed."
  sha="$(json_field "$qrun" .head_sha)"
  [ -n "$sha" ] || refuse "Run ${quickstart_run} names no commit."
  status="$(get "${api}/compare/main...${sha}" | jq -r '.status // ""')" \
    || unreadable "The comparison of ${sha} with main could not be read."
  case "$status" in
    identical | behind) ;;
    *) refuse "The commit ${sha} of run ${quickstart_run} is not on main (compare status '${status}')." ;;
  esac
}

# quickstart_run_facts: refuse unless the run is a dispatch of quickstart.yaml on main, concluded
# success, and created after the resumed run. An empty time fails closed.
quickstart_run_facts() {
  local qtime rtime
  quickstart_run_source
  [ "$(json_field "$qrun" .conclusion)" = success ] \
    || refuse "Run ${quickstart_run} did not succeed (conclusion $(jq -r '.conclusion // "none"' <<<"$qrun"))."
  qtime="$(json_field "$qrun" .created_at)" rtime="$(json_field "$run" .created_at)"
  { [ -n "$qtime" ] && [ -n "$rtime" ]; } \
    || refuse "The creation time of run ${quickstart_run} or of run ${run_id} could not be read, so their order is unknown."
  [[ "$qtime" > "$rtime" ]] \
    || refuse "Run ${quickstart_run} is not newer than run ${run_id}, so it did not test what that run published."
}

# verdicts_pass FILE VERSION: every line of every tsv in the zip FILE is a four-field verdict that
# says PASS for "chart VERSION" (an empty tsv, or none, fails), and prints the first line that does not.
verdicts_pass() {
  local lines
  lines="$(unzip -p "$1" '*.tsv' 2>/dev/null || true)"
  awk -F'\t' -v want="chart $2" 'NF != 4 || $2 != "PASS" || $3 != want { print; bad = 1; exit } END { exit (NR == 0 || bad) }' <<<"$lines" > "${work}/badline" \
    || { head -c 200 "${work}/badline"; return 1; }
}

# quickstart_run_verdicts VERSION: refuse unless the run kept exactly one verdict artifact (the proof
# run uses repeat=1, which the run's own record does not state reliably otherwise) and every line of it
# says PASS for "chart VERSION", the published final.
quickstart_run_verdicts() {
  local version="$1" qartifacts urls count bad
  qartifacts="$(get "${api}/actions/runs/${quickstart_run}/artifacts?per_page=100")" \
    || unreadable "The artifacts of run ${quickstart_run} could not be read."
  [ "$(jq -r '.total_count // 0' <<<"$qartifacts")" -le 100 ] \
    || refuse "Run ${quickstart_run} has more than 100 artifacts, so its verdicts cannot all be read."
  urls="$(jq -r --arg p "$verdict_prefix" '.artifacts[] | select((.name | startswith($p)) and (.expired | not)) | .archive_download_url' <<<"$qartifacts")"
  [ -n "$urls" ] || refuse "Run ${quickstart_run} kept no verdict artifacts (${verdict_prefix}*, kept 7 days), so what it tested cannot be read."
  count="$(grep -c . <<<"$urls")"
  [ "$count" -eq 1 ] \
    || refuse "Run ${quickstart_run} kept ${count} verdict artifacts; the proof run must be a single quickstart (repeat 1), so one passing copy cannot stand for several."
  download "$urls" "${work}/verdict.zip" || unreadable "The verdict artifact of run ${quickstart_run} could not be downloaded."
  bad="$(verdicts_pass "${work}/verdict.zip" "$version")" \
    || refuse "Run ${quickstart_run} did not pass for the published chart ${version} (its verdict: '${bad}')."
}

# quickstart_proven VERSION: the resumed run's own quickstart succeeded, or QUICKSTART_RUN proves the
# published chart installs.
quickstart_proven() {
  [ "$quickstart" = success ] && return 0
  [ -n "$quickstart_run" ] \
    || refuse "The quickstart of run ${run_id} did not succeed (${quickstart}). Fix forward with the next candidate, or pass quickstart_run: the id of a Quickstart run on main, after run ${run_id}, that passed for chart $1."
  local qcode
  qcode="$(curl -sS --retry 3 --retry-all-errors -o "${work}/qrun.json" -w '%{http_code}' \
    -H "Authorization: Bearer ${GH_TOKEN}" -H "Accept: application/vnd.github+json" \
    "${api}/actions/runs/${quickstart_run}")" || unreadable "Run ${quickstart_run} could not be read."
  case "$qcode" in
    200) qrun="$(cat "${work}/qrun.json")" ;;
    404) refuse "Run ${quickstart_run} does not exist in ${repo}." ;;
    *) unreadable "The lookup of run ${quickstart_run} answered ${qcode}." ;;
  esac
  quickstart_run_facts
  quickstart_run_verdicts "$1"
  echo "The quickstart of run ${run_id} did not succeed; Quickstart run ${quickstart_run} passed for chart $1 on main, which proves the published chart installs."
}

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
quickstart_proven "$version"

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
