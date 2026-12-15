#!/usr/bin/env bash
# Fails when a job checks out into the workspace root after it checked out into a path.
#
# actions/checkout deletes the contents of the directory it checks out into when that directory
# is not a git repository of the same remote. A checkout into the workspace root (no `path`) runs
# in a root that holds no .git when an earlier step checked out into `.ci` or `release`, so it deletes that
# directory and everything else in the root, whatever `clean` says. The Quickstart's released path
# failed this way: ".ci/.github/scripts/quickstart-released.sh: No such file". A job that needs two
# checkouts puts each in its own path, or checks out the root first.
#
# Usage: check-workflow-checkouts.sh [WORKFLOW.yaml ...]   (default: every workflow under .github/workflows)
# Exit status: 0 clean, 1 findings (one line each), 64 a tool or file error. Needs yq (v4).
# Tested by test-check-workflow-checkouts.sh.
set -euo pipefail

command -v yq >/dev/null || { echo "yq is required" >&2; exit 64; }

files=("$@")
if [ "${#files[@]}" -eq 0 ]; then
  shopt -s nullglob
  files=(.github/workflows/*.yaml .github/workflows/*.yml)
fi
[ "${#files[@]}" -gt 0 ] || { echo "check-workflow-checkouts: no workflow files" >&2; exit 64; }

findings=0

# checkouts FILE: one line per checkout step, "JOB<TAB>STEP<TAB>PATH" (PATH empty for the workspace root), in order.
checkouts() {
  # shellcheck disable=SC2016  # $job is a yq variable, not the shell's
  yq -r '.jobs | to_entries | .[] | .key as $job | (.value.steps // []) | to_entries | .[]
    | select((.value.uses // "") | test("^actions/checkout@"))
    | [$job, (.value.name // ("step " + (.key | tostring))), ((.value.with.path // "") | sub("^\\./?$", ""))] | @tsv' "$1"
}

check_file() {
  local file="$1" job step path last_job="" seen_path=""
  [ -f "$file" ] || { echo "check-workflow-checkouts: no such file: ${file}" >&2; exit 64; }
  while IFS=$'\t' read -r job step path; do
    if [ "$job" != "$last_job" ]; then last_job="$job" seen_path=""; fi
    if [ -n "$path" ]; then
      seen_path="${seen_path:-$path}"
    elif [ -n "$seen_path" ]; then
      echo "${file}: job ${job}: step \"${step}\" checks out into the workspace root after a checkout into ${seen_path}, which it deletes"
      findings=1
    fi
  done < <(checkouts "$file")
}

for f in "${files[@]}"; do check_file "$f"; done
exit "$findings"
