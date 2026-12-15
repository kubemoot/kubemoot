#!/usr/bin/env bash
# Check the structure the arm64 image builds must keep (the reviewer's checklist as a check). The hosted arm64 build
# and the in-cluster index are shared workflows of kubemoot/release-actions; a workflow here holds only the calls:
#   - `build-image-arm64` calls build-arm64-image.yaml pinned by a full commit sha, on main only, with
#     `permissions: contents: read`, no `secrets:` and no secret, Harbor or registry value in its inputs;
#   - `index` calls index-arm64-image.yaml pinned by a full commit sha, on main only, after both builds
#     (a failed arm64 build fails the component's release), with the archive's sha256 and `secrets: inherit`;
#   - no job here runs on a hosted arm64 runner itself;
#   - a workflow that calls build-go-binary-image.yaml builds the same binary in its test job as the arm64
#     build gets from the inputs `module`, `package` and `version-var`, so the two architectures cannot drift apart.
#
# Usage: check-arm64-jobs.sh [WORKFLOW.yaml ...]   (default: the build and CI workflows that
#        build an image, under .github/workflows of the current directory)
# Exit status: 0 clean, 1 findings, 64 a tool or file error. Needs yq (v4) and jq.
# Tested by test-check-arm64-jobs.sh.
set -euo pipefail

for tool in yq jq; do command -v "$tool" >/dev/null || { echo "$tool is required" >&2; exit 64; }; done

findings=0
finding() { echo "$1: $2"; findings=1; }

# arm_jobs FILE KIND: the ids of the jobs that call the shared workflow KIND (build or index) of release-actions.
arm_jobs() {
  yq -o=json ".jobs | to_entries | map(select((.value.uses // \"\") | test(\"/${2}-arm64-image\\\\.yaml@\"))) | .[].key" "$1" | jq -r '.'
}

# job_json FILE JOB: the job as JSON.
job_json() { yq -o=json ".jobs.\"$2\" // {}" "$1"; }

# check_pinned FILE JOB JSON: the call is pinned by a full commit sha.
check_pinned() {
  jq -e '.uses | test("@[0-9a-f]{40}( |$)")' <<<"$3" >/dev/null || finding "$1" "$2: the shared workflow is not pinned by a full commit sha"
}

# check_hosted_call FILE JOB: the call of the hosted arm64 build. The job itself lives in kubemoot/release-actions
# (build-arm64-image.yaml): here it must be called on main only, read-only, and with no secret.
check_hosted_call() {
  local file="$1" id="$2" job
  job="$(job_json "$file" "$id")"
  check_pinned "$file" "$id" "$job"
  jq -e '.if // "" | contains("refs/heads/main")' <<<"$job" >/dev/null || finding "$file" "${id} must build on main only (if: github.ref == 'refs/heads/main')"
  [ "$(jq -c '.permissions' <<<"$job")" = '{"contents":"read"}' ] || finding "$file" "${id} must have exactly permissions: contents: read"
  jq -e 'has("secrets") | not' <<<"$job" >/dev/null || finding "$file" "${id} must pass no secrets to the hosted arm64 build"
  if grep -qiE 'secrets\.|vars\.|HARBOR|registry' <<<"$(jq -c '.with // {}' <<<"$job")"; then
    finding "$file" "${id} must pass no secret, Harbor or registry value to the hosted arm64 build"
  fi
}

# check_index_call FILE JOB ARM: the call of the in-cluster index: after both builds, on main, with the artifact's sha256.
check_index_call() {
  local file="$1" id="$2" arm="$3" job
  job="$(job_json "$file" "$id")"
  check_pinned "$file" "$id" "$job"
  jq -e '.if // "" | contains("refs/heads/main")' <<<"$job" >/dev/null || finding "$file" "${id} must run on main only"
  jq -e --arg arm "$arm" '(.needs // []) | (if type == "array" then . else [.] end) | (index($arm) != null) and (index("build-image") != null)' <<<"$job" >/dev/null \
    || finding "$file" "${id} must need build-image and ${arm}"
  jq -e --arg arm "$arm" '.with.sha256 // "" | contains("needs." + $arm + ".outputs.sha256")' <<<"$job" >/dev/null \
    || finding "$file" "${id} must pass the sha256 of the archive: needs.${arm}.outputs.sha256"
  [ "$(jq -r '.secrets // ""' <<<"$job")" = "inherit" ] || finding "$file" "${id} needs secrets: inherit (the Harbor credentials stay in-cluster)"
}

# check_calls FILE: the hosted build and the index come as a pair, as calls; no job of this repository runs on a hosted arm64 runner.
check_calls() {
  local file="$1" arm index n_arm n_index
  if [ -n "$(yq -o=json '[.jobs[] | select(.["runs-on"] == "ubuntu-24.04-arm")] | .[]' "$file")" ]; then
    finding "$file" "a job runs on ubuntu-24.04-arm here: the hosted arm64 build is the shared workflow of kubemoot/release-actions, called"
  fi
  arm="$(arm_jobs "$file" build)"
  index="$(arm_jobs "$file" index)"
  n_arm="$(grep -c . <<<"$arm" || true)"
  n_index="$(grep -c . <<<"$index" || true)"
  if [ "$n_arm" -eq 0 ] && [ "$n_index" -eq 0 ]; then return 0; fi
  [ "$n_arm" -eq 1 ] || { finding "$file" "want one call of build-arm64-image.yaml, found ${n_arm}"; return 0; }
  [ "$n_index" -eq 1 ] || { finding "$file" "want one call of index-arm64-image.yaml, found ${n_index}"; return 0; }
  check_hosted_call "$file" "$arm"
  check_index_call "$file" "$index" "$arm"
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
    check_calls "$file"
    check_go_caller "$file"
  done
  [ "$findings" -eq 0 ] && echo "arm64 jobs: ${#files[@]} workflows checked, clean"
  return "$findings"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
