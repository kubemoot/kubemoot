#!/usr/bin/env bash
# Check the structure the arm64 image builds must keep (the reviewer's checklist as a check):
#   - the hosted arm64 job (`build-image-arm64`) runs on ubuntu-24.04-arm, has the permissions
#     `contents: read` and nothing else, builds on main only, holds no secret, no Harbor or
#     registry value and no registry login, and every action it uses is a local one or pinned
#     by a full commit sha: Harbor is pushed to from the homelab runner alone;
#   - the `index` job runs on homelab-runners, builds on main only, and waits for both the
#     amd64 build and the arm64 build, so a failed arm64 build fails the component's release;
#   - a workflow that calls build-go-binary-image.yaml builds the same binary in its test job as
#     the arm64 job builds from the inputs `module`, `package` and `version-var`, so the two
#     architectures cannot drift apart.
#
# Usage: check-arm64-jobs.sh [WORKFLOW.yaml ...]   (default: the build and CI workflows that
#        build an image, under .github/workflows of the current directory)
# Exit status: 0 clean, 1 findings, 64 a tool or file error. Needs yq (v4) and jq.
# Tested by test-check-arm64-jobs.sh.
set -euo pipefail

for tool in yq jq; do command -v "$tool" >/dev/null || { echo "$tool is required" >&2; exit 64; }; done

findings=0
finding() { echo "$1: $2"; findings=1; }

# job_json FILE JOB: the job as JSON, or empty when the workflow has no such job.
job_json() { yq -o=json ".jobs.\"$2\" // {}" "$1"; }

# check_arm64_job FILE: the hosted job's rules.
check_arm64_job() {
  local file="$1" job text
  job="$(job_json "$file" build-image-arm64)"
  [ "$job" != "{}" ] || return 0
  text="$(jq -r '.' <<<"$job")"
  [ "$(jq -r '.["runs-on"]' <<<"$job")" = "ubuntu-24.04-arm" ] || finding "$file" "build-image-arm64 must run on ubuntu-24.04-arm"
  [ "$(jq -c '.permissions' <<<"$job")" = '{"contents":"read"}' ] || finding "$file" "build-image-arm64 must have exactly permissions: contents: read"
  jq -e '.if // "" | contains("refs/heads/main")' <<<"$job" >/dev/null || finding "$file" "build-image-arm64 must build on main only (if: github.ref == 'refs/heads/main')"
  if grep -qiE 'secrets\.|HARBOR|vars\.REGISTRY|crane auth|docker login|homelab-runners|harbor' <<<"$text"; then
    finding "$file" "build-image-arm64 must hold no secret, Harbor or registry value, login or homelab runner"
  fi
  local bad
  bad="$(jq -r '[.steps[]? | .uses? // empty | select(startswith("./") | not) | select(test("@[0-9a-f]{40}( |$)") | not)] | .[]' <<<"$job")"
  [ -z "$bad" ] || finding "$file" "build-image-arm64 uses an action not pinned by a full commit sha: ${bad}"
}

# check_index_job FILE: the in-cluster job's rules; a workflow with an arm64 job needs one.
check_index_job() {
  local file="$1" job arm
  arm="$(job_json "$file" build-image-arm64)"
  job="$(job_json "$file" index)"
  if [ "$arm" = "{}" ]; then
    [ "$job" = "{}" ] || finding "$file" "index job without a build-image-arm64 job"
    return 0
  fi
  [ "$job" != "{}" ] || { finding "$file" "build-image-arm64 without an index job"; return 0; }
  [ "$(jq -r '.["runs-on"]' <<<"$job")" = "homelab-runners" ] || finding "$file" "index must run on homelab-runners"
  jq -e '.if // "" | contains("refs/heads/main")' <<<"$job" >/dev/null || finding "$file" "index must run on main only"
  jq -e '(.needs // []) | (if type == "array" then . else [.] end) | (index("build-image-arm64") != null) and (index("build-image") != null)' <<<"$job" >/dev/null \
    || finding "$file" "index must need build-image and build-image-arm64"
}

# check_go_caller FILE: the caller's test job and the arm64 inputs describe the same build.
check_go_caller() {
  local file="$1" job inputs name module package var line
  job="$(yq -o=json '[.jobs[] | select((.uses // "") | test("build-go-binary-image.yaml$"))] | .[0] // {}' "$file")"
  [ "$job" != "{}" ] || return 0
  module="$(jq -r '.with.module // ""' <<<"$job")"
  package="$(jq -r '.with.package // ""' <<<"$job")"
  var="$(jq -r '.with["version-var"] // ""' <<<"$job")"
  name="$(jq -r '.with.binary // ""' <<<"$job")"
  { [ -n "$module" ] && [ -n "$package" ]; } || { finding "$file" "the build-go-binary-image call needs module and package"; return 0; }
  inputs="${name}"
  line="$(grep -E 'run: .*go-build-static\.sh' "$file" | head -n 1 || true)"
  [ -n "$line" ] || { finding "$file" "no go-build-static.sh step to compare with the arm64 inputs"; return 0; }
  grep -qF -- " ${inputs} ${package}" <<<"$line" \
    || finding "$file" "the test job builds '${line##*go-build-static.sh }' but the arm64 job builds ${inputs} ${package}"
  if [ -n "$var" ]; then
    grep -qF -- "--x \"${var}=\${GITHUB_SHA::8}\"" <<<"$line" || finding "$file" "the test job does not stamp ${var} with the commit as the arm64 job does"
  else
    grep -qF -- '--x' <<<"$line" && finding "$file" "the test job stamps a variable; set version-var so the arm64 job does the same"
  fi
  local wd
  wd="$(grep -B1 -E 'run: .*go-build-static\.sh' "$file" | grep -oE 'working-directory: .*' | head -n 1 | sed 's/working-directory: //' || true)"
  [ "$wd" = "$module" ] || finding "$file" "the test job builds in '${wd}' but the arm64 job builds in '${module}'"
}

main() {
  local files=("$@")
  if [ "${#files[@]}" -eq 0 ]; then
    local f
    for f in .github/workflows/build-*-image.yaml .github/workflows/ci*.yaml; do
      [ -f "$f" ] && files+=("$f")
    done
  fi
  local file
  for file in "${files[@]}"; do
    [ -f "$file" ] || { echo "no such file: ${file}" >&2; exit 64; }
    check_arm64_job "$file"
    check_index_job "$file"
    check_go_caller "$file"
  done
  [ "$findings" -eq 0 ] && echo "arm64 jobs: ${#files[@]} workflows checked, clean"
  return "$findings"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
