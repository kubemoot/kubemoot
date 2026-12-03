#!/usr/bin/env bash
# Check 1 of 4: the ADL is well formed. Structure (DEFINE COMPONENT, DESCRIPTION, PATHS, then rules; a rule
# may be followed by CHECKED IN <repository> or RUNS IN <stage>),
# a unique id per rule, and every named component (a PATHS entry) exists in the repository.
# Usage: verify/lint-adl.sh [adl-dir] [repo-root]    exit 0 = well formed
set -uo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
adl_dir="${1:-${here}/adl}"
root="${2:-$(cd "${here}/.." && pwd)}"
known_repos="kmctl crews kubemoot-docs vscode-crewforge release-actions"
# Stages a runtime rule runs in, after a deploy, never on a pull request.
known_stages="integration-test"

failures=0
fail() { echo "ADL ${file:-}:${lineno:-0}: $*" >&2; failures=$((failures + 1)); }

shopt -s nullglob
files=("${adl_dir}"/*.adl)
[ "${#files[@]}" -gt 0 ] || { echo "ADL: no .adl files in ${adl_dir}" >&2; exit 1; }

declare -A seen_id seen_component
for file in "${files[@]}"; do
  rel="${file#"${adl_dir}"/}"
  file="${rel}"
  lineno=0
  state=none        # none | defined | described | pathed (after PATHS) 
  component=""; rules_in_component=0; last_was_rule=0
  if LC_ALL=C grep -nP '[^\x00-\x7F]' "${adl_dir}/${rel}" >/dev/null; then
    lineno="$(LC_ALL=C grep -nP '[^\x00-\x7F]' "${adl_dir}/${rel}" | head -1 | cut -d: -f1)"
    fail "non-ASCII character (no em or en dashes; use a hyphen, comma or colon)"
  fi
  close_component() {
    if [ -n "${component}" ] && [ "${rules_in_component}" -eq 0 ]; then fail "component ${component} has no rule"; fi
  }
  while IFS= read -r line || [ -n "${line}" ]; do
    lineno=$((lineno + 1))
    case "${line}" in ''|'#'*) continue ;; esac
    if [[ "${line}" =~ ^[[:space:]] ]]; then fail "a line starts with whitespace; every ADL statement is one line at column 0"; continue; fi
    case "${line}" in
      "DEFINE COMPONENT "*)
        close_component
        component="${line#DEFINE COMPONENT }"; rules_in_component=0; last_was_rule=0; state=defined
        [[ "${component}" =~ ^[a-z0-9]+(-[a-z0-9]+)*$ ]] || fail "component name '${component}' is not lower-case words joined by hyphens"
        [ -z "${seen_component[${component}]:-}" ] || fail "component ${component} is defined twice"
        seen_component[${component}]=1 ;;
      "DESCRIPTION "*)
        [ "${state}" = defined ] || fail "DESCRIPTION must follow DEFINE COMPONENT directly"
        [ -n "${line#DESCRIPTION }" ] || fail "DESCRIPTION is empty"
        state=described; last_was_rule=0 ;;
      "PATHS "*)
        [ "${state}" = described ] || fail "PATHS must follow the component's DESCRIPTION"
        for p in ${line#PATHS }; do
          [ -e "${root}/${p}" ] || fail "named component does not exist: ${p}"
        done
        state=pathed; last_was_rule=0 ;;
      "ASSERT ["*|"NEVER ["*|"WHEN ["*)
        [ "${state}" = pathed ] || fail "a rule needs DEFINE COMPONENT, DESCRIPTION and PATHS before it"
        if [[ "${line}" =~ ^(ASSERT|NEVER|WHEN)\ \[([a-z0-9]+(-[a-z0-9]+)*)\]\ (.+)$ ]]; then
          id="${BASH_REMATCH[2]}"; text="${BASH_REMATCH[4]}"
          [ -z "${seen_id[${id}]:-}" ] || fail "rule id ${id} is already used in ${seen_id[${id}]}"
          seen_id[${id}]="${rel}"
          if [ "${line%% *}" = WHEN ] && [[ "${text}" != *" THEN "* ]]; then fail "WHEN rule ${id} has no THEN"; fi
        else
          fail "a rule is KEYWORD [id] text, the id lower-case words joined by hyphens: ${line}"
        fi
        rules_in_component=$((rules_in_component + 1)); last_was_rule=1 ;;
      "CHECKED IN "*)
        [ "${last_was_rule}" -eq 1 ] || fail "CHECKED IN must directly follow the rule it moves to another repository"
        repo="${line#CHECKED IN }"
        [[ " ${known_repos} " == *" ${repo} "* ]] || fail "CHECKED IN names an unknown repository '${repo}' (known: ${known_repos})"
        last_was_rule=0 ;;
      "RUNS IN "*)
        [ "${last_was_rule}" -eq 1 ] || fail "RUNS IN must directly follow the rule it moves to a deployed-system workflow"
        stage="${line#RUNS IN }"
        [[ " ${known_stages} " == *" ${stage} "* ]] || fail "RUNS IN names an unknown stage '${stage}' (known: ${known_stages})"
        last_was_rule=0 ;;
      *) fail "unknown statement: ${line}" ;;
    esac
  done <"${adl_dir}/${rel}"
  close_component
done

if [ "${failures}" -gt 0 ]; then echo "lint-adl: ${failures} problem(s)" >&2; exit 1; fi
echo "lint-adl: ${#seen_id[@]} rules in ${#files[@]} files are well formed"
