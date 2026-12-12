#!/usr/bin/env bash
# Release status of every public Kubemoot repository: the latest published release, the
# newest release candidate after it, and the user-facing commits not yet published, with
# breaking changes flagged. A repository with unpublished breaking changes is not released
# yet, and its users cannot reach the new Kubemoot API. Publish Release runs this after it
# dispatches the clients, and puts the output in its run summary; the umbrella repository's
# scripts/release-status.sh is the same check for a person at a terminal.
#
# This is the one implementation; the umbrella repository's scripts/release-status.sh runs it.
#
# Usage: release-status.sh [--markdown] [repo ...]   (default: the six public repositories)
#        release-status.sh --since SHA REPO          the count of user-facing commits on main past SHA
#        release-status.sh --newest-candidate REPO   the newest release candidate and its commit: "TAG SHA"
# The two machine-readable modes print one line and nothing else, for the release preflight, with
# the filters of the report above (count_user_facing, newest_candidate). Their exit status: 0 printed,
# 1 nothing to print (no published release, so no candidate line to name; no candidate), 2 could not
# read, 64 usage.
# Needs gh (authenticated) and git. --markdown prints a list for a GitHub step summary.
# RELEASE_STATUS_MIN_AGE_HOURS=N (default 0) counts only breaking changes committed more than
# N hours ago, so the daily check does not raise an issue for a change merged minutes ago.
# A repository that has never been released (the API answers 404) is reported as such and is
# not a failure. Any other API or git error is reported as "UNKNOWN" for that repository: the
# check could not tell.
# Exit status, as bits: 1 = a repository holds unpublished breaking changes; 2 = the check
# failed for a repository (UNKNOWN); 3 = both; 0 = every repository reported cleanly. Any status
# above 3 (64 for a bad RELEASE_STATUS_MIN_AGE_HOURS, anything else from a crash) means the check
# itself did not run: callers must treat it as "could not check", never as clean.
# Tested by test-release-status.sh.
set -euo pipefail

OWNER="${RELEASE_STATUS_OWNER:-kubemoot}"
markdown=false
repos=()
mode=report
for arg in "$@"; do
  case "$arg" in
    --markdown) markdown=true ;;
    --since) mode=since ;;
    --newest-candidate) mode=candidate ;;
    *) repos+=("$arg") ;;
  esac
done
GRACE_HOURS="${RELEASE_STATUS_MIN_AGE_HOURS:-0}"
case "$GRACE_HOURS" in
  ''|*[!0-9]*) echo "release-status: RELEASE_STATUS_MIN_AGE_HOURS must be a whole number, got '${GRACE_HOURS}'" >&2; exit 64 ;;
esac
[ "$mode" != report ] || [ "${#repos[@]}" -gt 0 ] || repos=(kubemoot crews kmctl vscode-crewforge kubemoot-docs release-actions)

# The commits that carry a user-facing conventional prefix, from subjects on stdin.
count_user_facing() {
  grep -cE '^(feat|fix|perf)(\([^)]*\))?!?:' || true
}

# The user-facing commits among the compare query's commit lines on stdin ("<flag><TAB><subject>").
user_facing_in() {
  cut -f2- | count_user_facing
}

# The subjects that mark a breaking change (type!:, or a BREAKING CHANGE footer the compare
# query appends to the subject), from the compare query's commit lines on stdin. A commit
# line is "<flag><TAB><subject>"; the flag is 1 for a commit younger than
# RELEASE_STATUS_MIN_AGE_HOURS, which is not reported. The flag is its own field, so no
# subject text can set or clear it.
breaking_subjects() {
  awk -F'\t' '$1 == "0" { print substr($0, 3) }' \
    | { grep -E '^[a-z]+(\([^)]*\))?!:|\[BREAKING CHANGE in the body\]$' || true; }
}

# The jq program of the compare query: the number of commits ahead on the first line, then
# one "<young flag><TAB><subject>" line per commit.
compare_filter() {
  cat <<JQ
.ahead_by, (.commits[].commit
  | [ (if ${GRACE_HOURS} > 0 and ((.committer.date | fromdateiso8601) > (now - ${GRACE_HOURS} * 3600)) then 1 else 0 end),
      ((.message | split("\n")[0]) + (if (.message | test("(^|\n)BREAKING[ -]CHANGE")) then " [BREAKING CHANGE in the body]" else "" end)) ]
  | @tsv)
JQ
}

# compare_since BASE REPO: the compare query's answer for BASE...main (see compare_filter).
compare_since() {
  gh_read "repos/${OWNER}/${2}/compare/${1}...main" "$(compare_filter)"
}

# The newest release candidate with the release's tag prefix, from `git ls-remote` output on
# stdin. Arg: the latest release tag.
newest_candidate() {
  local prefix="${1%%[0-9]*}"
  sed 's|.*refs/tags/||' | grep -E -- "^${prefix}[0-9.]+-rc\.[0-9]+$" | sort -V | tail -1 || true
}

# The commit of TAG (arg) from `git ls-remote --tags` output on stdin: the peeled line of an
# annotated tag (the release tags are annotated), else the tag's own.
tag_commit() {
  awk -F'\t' -v t="refs/tags/$1" '$2 == t "^{}" { peeled = $1 } $2 == t { own = $1 } END { print (peeled != "" ? peeled : own) }'
}

# One line per repository, printed in the chosen format. Args: line
emit() {
  if $markdown; then printf -- '- %s\n' "$1"; else printf '%s\n' "$1"; fi
}

emit_breaking() {
  if $markdown; then printf '  - UNPUBLISHED BREAKING: %s\n' "$1"; else printf '    UNPUBLISHED BREAKING: %s\n' "$1"; fi
}

# gh_read ROUTE JQ: the API answer on stdout. Fails with the error text on stderr, and with
# status 44 when the API answered 404.
gh_read() {
  local err rc=0
  err="$(mktemp)"
  gh api "$1" -q "$2" 2>"$err" || rc=$?
  if [ "$rc" -ne 0 ]; then
    if grep -qE 'HTTP 404|Not Found' "$err"; then rc=44; fi
    head -n 1 "$err" >&2
    rm -f "$err"
    return "$rc"
  fi
  rm -f "$err"
}

# unknown REPO WHAT DETAIL: report a repository the check could not read.
unknown() {
  emit "${1}: UNKNOWN, could not read ${2}: ${3:-no detail}"
}

# status_of REPO: prints the repository's line. Returns 1 for unpublished breaking changes,
# 2 when the check could not read the repository, 0 otherwise.
status_of() {
  local repo="$1" latest compare ahead commits user bang rc line err rc_status=0
  latest="$(gh_read "repos/${OWNER}/${repo}/releases/latest" .tag_name 2>"${work}/err")" || rc_status=$?
  err="$(cat "${work}/err")"
  if [ "$rc_status" -eq 44 ]; then
    emit "${repo}: no published release"
    return 0
  elif [ "$rc_status" -ne 0 ] || [ -z "$latest" ]; then
    unknown "$repo" "the latest release" "${err:-empty answer}"
    return 2
  fi
  compare="$(compare_since "$latest" "$repo" 2>"${work}/err")" || { unknown "$repo" "the commits since ${latest}" "$(cat "${work}/err")"; return 2; }
  ahead="$(head -n 1 <<<"$compare")"
  commits="$(tail -n +2 <<<"$compare")"
  user="$(user_facing_in <<<"$commits")"
  bang="$(breaking_subjects <<<"$commits")"
  rc="$(git ls-remote --tags --refs "https://github.com/${OWNER}/${repo}" 2>"${work}/err")" \
    || { unknown "$repo" "the tags" "$(head -n 1 "${work}/err")"; return 2; }
  rc="$(newest_candidate "$latest" <<<"$rc")"
  emit "${repo}: released ${latest}; main is ${ahead:-?} commit(s) ahead, ${user} user-facing; newest candidate ${rc:-none}"
  if [ -n "$bang" ]; then
    while IFS= read -r line; do emit_breaking "$line"; done <<<"$bang"
    return 1
  fi
}

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# usage_error: a mode needs its arguments.
usage_error() { echo "usage: release-status.sh --since SHA REPO | --newest-candidate REPO" >&2; exit 64; }

# since_mode SHA REPO: the count of user-facing commits on main past SHA.
since_mode() {
  local compare
  compare="$(compare_since "$1" "$2" 2>"${work}/err")" || { head -n 1 "${work}/err" >&2; return 2; }
  tail -n +2 <<<"$compare" | user_facing_in
}

# candidate_mode REPO: "TAG SHA" of the newest candidate after the latest release.
candidate_mode() {
  local repo="$1" latest tags tag rc=0
  latest="$(gh_read "repos/${OWNER}/${repo}/releases/latest" .tag_name 2>"${work}/err")" || rc=$?
  if [ "$rc" -eq 44 ]; then return 1; fi
  if [ "$rc" -ne 0 ] || [ -z "$latest" ]; then head -n 1 "${work}/err" >&2; return 2; fi
  tags="$(git ls-remote --tags "https://github.com/${OWNER}/${repo}" 2>"${work}/err")" \
    || { head -n 1 "${work}/err" >&2; return 2; }
  tag="$(newest_candidate "$latest" <<<"$tags")"
  [ -n "$tag" ] || return 1
  echo "${tag} $(tag_commit "$tag" <<<"$tags")"
}

case "$mode" in
  since)
    [ "${#repos[@]}" -eq 2 ] && [[ "${repos[0]}" =~ ^[0-9a-f]{7,40}$ ]] || usage_error
    exit_status=0; since_mode "${repos[0]}" "${repos[1]}" || exit_status=$?
    exit "$exit_status" ;;
  candidate)
    [ "${#repos[@]}" -eq 1 ] || usage_error
    exit_status=0; candidate_mode "${repos[0]}" || exit_status=$?
    exit "$exit_status" ;;
esac

result=0
for repo in "${repos[@]}"; do
  rc=0
  status_of "$repo" || rc=$?
  result=$((result | rc))
done

if [ $((result & 1)) -ne 0 ]; then
  echo
  echo "Some repositories hold unpublished breaking changes: publish them with the release."
fi
if [ $((result & 2)) -ne 0 ]; then
  echo
  echo "The check could not read some repositories (UNKNOWN above): their status is not known."
fi
exit "$result"
