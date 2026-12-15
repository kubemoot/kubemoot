#!/usr/bin/env bash
# Fails when a GitHub Actions workflow or composite action breaks one of three rules that the
# OpenSSF Scorecard checks Token-Permissions, Pinned-Dependencies and Dangerous-Workflow read:
#   1. a workflow has no top-level `permissions:` (the default token would then be read-write);
#   2. a `uses:` names an action or reusable workflow by a tag or branch instead of a full 40
#      character commit sha (a local ./path and a docker:// image pinned by @sha256: are fine);
#   3. a workflow lists the `pull_request_target` trigger (it runs with the base repository's
#      secrets and token on code from a fork).
# Comments are ignored. Workflows are the files under a workflows/ directory; composite actions are
# the files named action.yml or action.yaml.
#
# Usage: check-workflow-policy.sh [dir ...]   (default: .github)
# Tested by test-check-workflow-policy.sh. Each repository holds a copy of this script; the
# canonical one is kubemoot/release-actions check-workflow-policy.sh.
set -euo pipefail

dirs=("$@")
[ "${#dirs[@]}" -gt 0 ] || dirs=(.github)

for d in "${dirs[@]}"; do
  [ -d "${d}" ] || { echo "check-workflow-policy: no such directory: ${d}" >&2; exit 2; }
done

failures=0
fail() { echo "::error file=$1::$2"; failures=$((failures + 1)); }

# uncomment FILE: the file without comments (a # at the start or after a space).
uncomment() { sed -E 's/(^|[[:space:]])#.*$//' "$1"; }

pinned() {
  case "$1" in
    ./*) return 0 ;;
    docker://*@sha256:*) [[ "$1" =~ @sha256:[0-9a-f]{64}$ ]] ;;
    *@*) [[ "${1##*@}" =~ ^[0-9a-f]{40}$ ]] ;;
    *) return 1 ;;
  esac
}

check_uses() {
  local file="$1" ref
  while IFS= read -r ref; do
    ref="${ref//\"/}"
    ref="${ref//\'/}"
    ref="${ref%%[[:space:]]*}"
    pinned "${ref}" || fail "${file}" "uses: ${ref} is not pinned to a full commit sha"
  done < <(uncomment "${file}" | sed -nE 's/^[[:space:]]*(-[[:space:]]+)?uses:[[:space:]]*(.+)$/\2/p')
}

check_workflow() {
  local file="$1" text
  text="$(uncomment "${file}")"
  grep -Eq '^permissions:' <<<"${text}" \
    || fail "${file}" "no top-level permissions: (set permissions: {} or the least a job needs)"
  if grep -Eq '(^|[^A-Za-z0-9_])pull_request_target([^A-Za-z0-9_]|$)' <<<"${text}"; then
    fail "${file}" "pull_request_target runs fork code with the base repository's token"
  fi
}

while IFS= read -r file; do
  check_uses "${file}"
  case "${file}" in */workflows/*) check_workflow "${file}" ;; esac
done < <(find "${dirs[@]}" \( -name node_modules -o -name .git \) -prune -o -type f \
  \( -path '*/workflows/*.yml' -o -path '*/workflows/*.yaml' -o -name action.yml -o -name action.yaml \) -print | sort)

if [ "${failures}" -gt 0 ]; then
  echo "check-workflow-policy: ${failures} problem(s)" >&2
  exit 1
fi
echo "Every workflow sets permissions, pins its actions by commit and avoids pull_request_target."
