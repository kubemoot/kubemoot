#!/usr/bin/env bash
# Checks that the push path filter of every component's release workflow covers every source
# directory the component is built from, so a change to a shared package rebuilds the image
# (and the chart pairing sees the image as behind) instead of leaving it stale:
#   - a Go module that replaces the operator module (replace ... => ../operator): every
#     operator package the module imports, directly or not (go list -deps), and the
#     operator's go.mod and go.sum, whose dependencies the module builds with;
#   - a Gradle build that includes another (includeBuild("../NAME")): NAME's sources;
#   - every .github/scripts/ file the release workflow, or a local reusable workflow it
#     calls (uses: ./.github/workflows/X.yaml, recursively), names in its text (run: lines and
#     with: inputs such as prepare: or arm64_stage:), and every script such a script sources.
#     An expression (${{ inputs.x }}) names no file and is skipped; the caller's own literal
#     value is in the caller's text, which is scanned too.
# The filter is the workflow's on.push.paths, read the way chart-image-pairing.sh reads it.
# It does not flag a filter that is broader than needed; it fails on one that is too narrow.
#
# Usage: check-release-paths.sh [REPO_ROOT]   (exit 0 = every filter covers its sources)
# Needs go on PATH for the Go modules. Tested by test-check-release-paths.sh.
set -euo pipefail

# shellcheck source=/dev/null
source "$(dirname "${BASH_SOURCE[0]}")/chart-image-pairing.sh"

root="$(cd "${1:-.}" && pwd)"
operator_module="github.com/kubemoot/kubemoot/operator"
missing=0

# Scripts that check or notify and shape no published artifact: a change to one must not rebuild
# an image, so the release filter need not cover it. One per line: NAME  reason.
non_shaping_scripts="golangci-lint.sh  lint only, and it runs on every pull request
dispatch-chart.sh  tells the chart release to run; the chart's own filter covers its build
report-held-chart.sh  makes a held chart candidate visible, builds nothing
wait-for-operator-chart.sh  waits for Flux to apply a chart, publishes nothing
run-state.sh  decides whether to start a release workflow, builds nothing"

# non_shaping SCRIPT: true when the repository-relative SCRIPT is in the list above.
non_shaping() {
  grep -qE "^${1##*/}[[:space:]]" <<<"$non_shaping_scripts"
}

# covered PATTERNS FILE: true when the release filter includes the repository-relative FILE.
covered() {
  [ -n "$(touches_filter "$1" "$2")" ]
}

# report MODULE SOURCE: one line for a source the module's release filter does not cover.
report() {
  echo "MISSING ${1}: ${2} is built into the image but release-${1}.yaml's push paths do not include it"
  missing=$((missing + 1))
}

# filter_of MODULE: the push paths of the module's release workflow; fails with a message
# when the workflow is missing or its filter cannot be read.
filter_of() {
  local workflow="${root}/.github/workflows/release-${1}.yaml" patterns
  [ -f "$workflow" ] || { echo "MISSING ${1}: no .github/workflows/release-${1}.yaml" >&2; return 1; }
  patterns="$(workflow_push_paths < "$workflow")" || { echo "MISSING ${1}: release-${1}.yaml has a push filter this check cannot read" >&2; return 1; }
  [ -n "$patterns" ] || { echo "MISSING ${1}: release-${1}.yaml has no on.push.paths" >&2; return 1; }
  printf '%s' "$patterns"
}

# check_go_module MODULE: the operator packages MODULE builds, as repository-relative files.
check_go_module() {
  local module="$1" patterns dir files file rel
  patterns="$(filter_of "$module")" || { missing=$((missing + 1)); return; }
  for file in operator/go.mod operator/go.sum; do
    covered "$patterns" "$file" || report "$module" "$file"
  done
  while IFS=$'\t' read -r dir files; do
    for file in $files; do
      rel="${dir#"${root}"/}/${file}"
      if ! covered "$patterns" "$rel"; then
        report "$module" "${dir#"${root}"/}/"
        break
      fi
    done
  done < <(cd "${root}/${module}" && go list -deps -f '{{with .Module}}{{if eq .Path "'"${operator_module}"'"}}{{$.Dir}}{{"\t"}}{{join $.GoFiles " "}}{{end}}{{end}}' ./... | grep -v '^$')
}

# check_gradle_module MODULE: the builds it includes.
check_gradle_module() {
  local module="$1" patterns included
  patterns="$(filter_of "$module")" || { missing=$((missing + 1)); return; }
  while read -r included; do
    covered "$patterns" "${included}/build.gradle.kts" || report "$module" "${included}/"
  done < <(sed -nE 's/^[[:space:]]*includeBuild\("\.\.\/([A-Za-z0-9_-]+)"\).*$/\1/p' "${root}/${module}/settings.gradle.kts")
}

scripts_dir=".github/scripts"
workflows_dir=".github/workflows"

# uncommented FILE: the file's text without comment lines.
uncommented() {
  grep -vE '^[[:space:]]*#' "$1" || true
}

# called_workflows FILE: the local reusable workflows FILE calls (repository-relative).
called_workflows() {
  uncommented "$1" | sed -nE "s#^[[:space:]]*uses:[[:space:]]*\./(${workflows_dir}/[A-Za-z0-9_.-]+)[[:space:]]*\$#\1#p"
}

# reachable_workflows WORKFLOW: WORKFLOW and every local workflow it calls, recursively.
reachable_workflows() {
  local queue="$1" seen="" next
  while [ -n "$queue" ]; do
    next="${queue%%$'\n'*}"
    if [ "$next" = "$queue" ]; then queue=""; else queue="${queue#*$'\n'}"; fi
    [ -f "${root}/${next}" ] || continue
    grep -qxF "$next" <<<"$seen" && continue
    seen="${seen:+${seen}$'\n'}${next}"
    queue="${queue:+${queue}$'\n'}$(called_workflows "${root}/${next}")"
  done
  printf '%s\n' "$seen"
}

# existing_scripts: reads names or paths on stdin, prints each that is a file of the scripts directory.
existing_scripts() {
  local ref
  while read -r ref; do
    [ -f "${root}/${scripts_dir}/${ref##*/}" ] && echo "${scripts_dir}/${ref##*/}"
  done
}

# script_refs FILE: the scripts directory files FILE names (a literal path; an expression names none).
script_refs() {
  uncommented "$1" | { grep -oE "${scripts_dir//./\\.}/[A-Za-z0-9_.-]+" || true; } | existing_scripts
}

# sourced_scripts SCRIPT: the scripts directory files SCRIPT sources (source X or . X).
sourced_scripts() {
  uncommented "${root}/$1" | { grep -E '^[[:space:]]*(source|\.)[[:space:]]' || true; } \
    | { grep -oE '[A-Za-z0-9_.-]+\.sh' || true; } | existing_scripts
}

# script_closure SCRIPTS: SCRIPTS and every script they source, recursively, one per line.
script_closure() {
  local queue="$1" seen="" next
  while [ -n "$queue" ]; do
    next="${queue%%$'\n'*}"
    if [ "$next" = "$queue" ]; then queue=""; else queue="${queue#*$'\n'}"; fi
    [ -n "$next" ] || continue
    grep -qxF "$next" <<<"$seen" && continue
    seen="${seen:+${seen}$'\n'}${next}"
    queue="${queue:+${queue}$'\n'}$(sourced_scripts "$next")"
  done
  printf '%s\n' "$seen"
}

# check_release_scripts COMPONENT: the scripts the release workflow's builds run.
check_release_scripts() {
  local component="$1" patterns workflow refs script
  patterns="$(filter_of "$component" 2>/dev/null)" || return 0
  refs=""
  while read -r workflow; do
    [ -n "$workflow" ] || continue
    refs="${refs}"$'\n'"$(script_refs "${root}/${workflow}")"
  done < <(reachable_workflows "${workflows_dir}/release-${component}.yaml")
  while read -r script; do
    [ -n "$script" ] || continue
    ! non_shaping "$script" || continue
    covered "$patterns" "$script" || report "$component" "$script"
  done < <(script_closure "$(sort -u <<<"$refs" | grep -v '^$' || true)" | sort -u)
}

for gomod in "${root}"/*/go.mod; do
  module="$(basename "$(dirname "$gomod")")"
  grep -qE "^replace ${operator_module} => \.\./operator" "$gomod" || continue
  check_go_module "$module"
done
for settings in "${root}"/*/settings.gradle.kts; do
  module="$(basename "$(dirname "$settings")")"
  grep -qE '^[[:space:]]*includeBuild\("\.\./' "$settings" || continue
  check_gradle_module "$module"
done
for release in "${root}/${workflows_dir}"/release-*.yaml; do
  [ -f "$release" ] || continue
  name="$(basename "$release" .yaml)"
  check_release_scripts "${name#release-}"
done

if [ "$missing" -gt 0 ]; then
  echo "${missing} source(s) would not rebuild their image when changed"
  exit 1
fi
echo "every release filter covers the sources its image is built from"
