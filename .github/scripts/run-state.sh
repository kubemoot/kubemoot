#!/usr/bin/env bash
# What the runs of a workflow on main say about a commit, for the scripts that start a release
# workflow only when none will build that commit. Source it after setting repo (OWNER/REPO); it
# needs gh and git.

# builds_this_commit SHA: whether a run of commit SHA builds the checked-out commit or one after it.
# A commit this checkout does not know counts, as newer.
builds_this_commit() {
  local head
  head=$(git rev-parse HEAD 2>/dev/null) || return 0
  [ "$1" = "$head" ] && return 0
  git cat-file -e "$1^{commit}" 2>/dev/null || return 0
  git merge-base --is-ancestor "$head" "$1" 2>/dev/null
}

# run_state WORKFLOW: what the newest runs of WORKFLOW on main say about the checked-out commit:
#   active  a run that has not finished builds it or a newer commit
#   forced  none is active, and a finished workflow_dispatch run (a forced release) built it or a newer commit
#   none    neither
# Fails when the runs cannot be read.
# shellcheck disable=SC2154 # repo is the caller's
run_state() {
  local rows status event sha seen=none
  rows=$(gh run list --repo "$repo" --workflow "$1" --branch main --limit 20 --json status,event,headSha \
    --jq '"ok", (.[] | "\(.status) \(.event) \(.headSha)")') || return 1
  [ "${rows%%$'\n'*}" = ok ] || return 1
  while read -r status event sha; do
    [ -n "$status" ] && [ "$status" != ok ] || continue
    builds_this_commit "$sha" || continue
    if [ "$status" != completed ]; then echo active; return 0; fi
    if [ "$event" = workflow_dispatch ]; then seen=forced; fi
  done <<<"$rows"
  echo "$seen"
}
