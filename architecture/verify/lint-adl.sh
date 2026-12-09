#!/usr/bin/env bash
# Check 1 of 4: the ADL is well formed. Statements are read by fitness/lib/adl.awk: a statement starts at column 0, an
# indented line continues it, and a "#" line is a reason.
#
# A component is DEFINE COMPONENT, DESCRIPTION, then what it covers (a PATHS line, or DEFINE <KIND> <name> AS <value>
# lines), then its rules. A rule is a headline, KEYWORD [id] text, optionally followed by CHECKED IN <repository> or
# RUNS IN <stage>, and by its cases, KEYWORD [id/case] text (WHEN <state> THEN [id/case] text for a boundary). A rule of
# one line is a rule with one case. Checked here: the structure, a unique id per rule and per case, every named path
# exists (a PATHS entry, or a word with a slash in a DEFINE ... AS), every DEFINE SOURCE has its reader in fitness/lib,
# no regular-expression character in a case line, and a tree for every case (fixtures/<id>/<case>[.<variant>]/ for a
# NEVER or WHEN case, healthy/<id>/<case>[.<variant>]/ for an ASSERT case, and healthy/<id>/base/ for a rule with cases).
# Usage: verify/lint-adl.sh [adl-dir] [repo-root] [architecture-dir]    exit 0 = well formed
set -uo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
adl_dir="${1:-${here}/adl}"
root="${2:-$(cd "${here}/.." && pwd)}"
arch="${3:-$(cd "${adl_dir}/.." && pwd)}"
known_repos="kmctl crews kubemoot-docs vscode-crewforge release-actions"
# Stages a runtime rule runs in, after a deploy, never on a pull request.
known_stages="integration-test"
id_re='[a-z0-9]+(-[a-z0-9]+)*'
# A bracket, a backslash, a caret, a dollar, a bar, a star, a plus, a question mark or a brace.
regex_chars='[][\^$|*+?{}]'

failures=0
fail() { echo "ADL ${file:-}:${lineno:-0}: $*" >&2; failures=$((failures + 1)); }

shopt -s nullglob
files=("${adl_dir}"/*.adl)
[ "${#files[@]}" -gt 0 ] || { echo "ADL: no .adl files in ${adl_dir}" >&2; exit 1; }

declare -A seen_id=() seen_component=() seen_case=() seen_source=() moved=()
cases=()        # id<TAB>case<TAB>keyword<TAB>file<TAB>line, for the tree check at the end
component=""; rules_in_component=0; state=none; headline=""; after_headline=0

close_component() {
  if [ -n "${component}" ] && [ "${rules_in_component}" -eq 0 ]; then fail "component ${component} has no rule"; fi
}

# check_paths <words>: every word that names a path (letters, digits and dots joined by slashes) must exist.
check_paths() {
  local w
  for w in $1; do
    [[ "${w}" =~ ^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)+/?$ ]] || continue
    [ -e "${root}/${w}" ] || fail "named path does not exist: ${w}"
  done
}

on_component() {
  close_component
  component="${text#DEFINE COMPONENT }"; rules_in_component=0; state=defined; headline=""
  [[ "${component}" =~ ^${id_re}$ ]] || fail "component name '${component}' is not lower-case words joined by hyphens"
  [ -z "${seen_component[${component}]:-}" ] || fail "component ${component} is defined twice"
  seen_component[${component}]=1
}

on_source() { # name
  [[ "$1" =~ ^${id_re}$ ]] || fail "source name '$1' is not lower-case words joined by hyphens"
  [ -z "${seen_source[$1]:-}" ] || fail "source $1 is defined twice"
  seen_source[$1]=1
  grep -qE "^arch_read_${1//-/_}\(\)" "${here}"/fitness/lib/*.sh || fail "source $1 has no reader arch_read_${1//-/_} in fitness/lib"
  [ "${state}" != defined ] || fail "DEFINE must follow the component's DESCRIPTION"
}

on_define() {
  if ! [[ "${text}" =~ ^DEFINE\ ([A-Z]+)\ (.+)\ AS\ (.+)$ ]]; then
    fail "a definition is DEFINE <KIND> <name> AS <what it is>: ${text}"; return
  fi
  local kind="${BASH_REMATCH[1]}" name="${BASH_REMATCH[2]}" value="${BASH_REMATCH[3]}"
  if [ "${kind}" = SOURCE ]; then on_source "${name}"; return; fi
  case "${state}" in
    none) fail "DEFINE ${kind} belongs to a component (only DEFINE SOURCE may stand alone)" ;;
    defined) fail "DEFINE must follow the component's DESCRIPTION" ;;
    *) [ "${rules_in_component}" -eq 0 ] || fail "DEFINE must come before the component's rules"; state=scoped ;;
  esac
  check_paths "${value}"
}

on_headline() {
  local id="${ref}"
  [ "${state}" = scoped ] || fail "a rule needs DEFINE COMPONENT, DESCRIPTION and PATHS or a DEFINE ... AS before it"
  if ! [[ "${text}" =~ ^(ASSERT|NEVER|WHEN)\ \[${id_re}\]\ (.+)$ ]]; then
    fail "a rule is KEYWORD [id] text, the id lower-case words joined by hyphens: ${text}"; return
  fi
  [ -z "${seen_id[${id}]:-}" ] || fail "rule id ${id} is already used in ${seen_id[${id}]}"
  seen_id[${id}]="${rel}"
  if [ "${keyword}" = WHEN ] && [[ "${text}" != *" THEN "* ]]; then fail "WHEN rule ${id} has no THEN"; fi
  headline="${id}"; rules_in_component=$((rules_in_component + 1)); after_headline=1
}

on_case() {
  local id="${ref%%/*}" case="${ref#*/}" rest
  [[ "${id}" =~ ^${id_re}$ && "${case}" =~ ^${id_re}$ ]] ||
    { fail "a case is KEYWORD [id/case] text, both lower-case words joined by hyphens: ${text}"; return; }
  [ "${id}" = "${headline}" ] || { fail "case ${ref} does not follow the headline of rule ${id} in its component"; return; }
  [ -z "${seen_case[${ref}]:-}" ] || fail "case ${ref} is already used"
  seen_case[${ref}]=1
  if [ "${keyword}" = WHEN ] && [[ "${text}" != *" THEN "* ]]; then fail "WHEN case ${ref} has no THEN"; fi
  rest="${text/"[${ref}]"/}"
  if [[ "${rest}" =~ ${regex_chars} ]]; then
    fail "case ${ref} holds a regular-expression character (${BASH_REMATCH[0]}): a case says in words what breaks the rule, and the function holds the pattern"
  fi
  cases+=("${id}"$'\t'"${case}"$'\t'"${keyword}"$'\t'"${rel}"$'\t'"${lineno}")
}

on_rule() {
  if [ -z "${ref}" ]; then fail "a rule is KEYWORD [id] text, the id lower-case words joined by hyphens: ${text}"
  elif [[ "${ref}" == */* ]]; then on_case
  else on_headline; fi
}

on_moved() { # what, value, known values: CHECKED IN or RUNS IN, directly after a rule's headline
  [ "${1}" = "CHECKED IN" ] && [ -n "${headline}" ] && moved[${headline}]=1
  [ "$4" -eq 1 ] || fail "$1 must directly follow the headline of the rule it moves"
  [[ " $3 " == *" $2 "* ]] || fail "$1 names an unknown value '$2' (known: $3)"
}

on_statement() {
  local prev="${after_headline}"
  after_headline=0
  case "${keyword}:${text}" in
    ORPHAN:*) fail "an indented line continues no statement: ${text}" ;;
    DEFINE:"DEFINE COMPONENT "*) on_component ;;
    DEFINE:*) on_define ;;
    DESCRIPTION:*)
      [ "${state}" = defined ] || fail "DESCRIPTION must follow DEFINE COMPONENT directly"
      [ -n "${text#DESCRIPTION}" ] || fail "DESCRIPTION is empty"
      state=described ;;
    PATHS:"PATHS "*)
      [ "${state}" = described ] || fail "PATHS must follow the component's DESCRIPTION"
      local p
      for p in ${text#PATHS }; do [ -e "${root}/${p}" ] || fail "named component does not exist: ${p}"; done
      state=scoped ;;
    ASSERT:*|NEVER:*|WHEN:*) on_rule ;;
    CHECKED:"CHECKED IN "*) on_moved "CHECKED IN" "${text#CHECKED IN }" "${known_repos}" "${prev}" ;;
    RUNS:"RUNS IN "*) on_moved "RUNS IN" "${text#RUNS IN }" "${known_stages}" "${prev}" ;;
    *) fail "unknown statement: ${text}" ;;
  esac
}

for path in "${files[@]}"; do
  rel="${path#"${adl_dir}"/}"
  file="${rel}"
  lineno=0
  if LC_ALL=C grep -nP '[^\x00-\x7F]' "${path}" >/dev/null; then
    lineno="$(LC_ALL=C grep -nP '[^\x00-\x7F]' "${path}" | head -1 | cut -d: -f1)"
    fail "non-ASCII character (no em or en dashes; use a hyphen, comma or colon)"
  fi
  component=""; rules_in_component=0; state=none; headline=""; after_headline=0
  # Fields joined by the unit separator, since read would merge two tabs around an empty field.
  while IFS=$'\037' read -r _ lineno keyword ref text; do
    on_statement
  done < <(awk -f "${here}/fitness/lib/adl.awk" "${path}" | tr '\t' '\037')
  close_component
done

# A tree for every case: the person who writes a case writes the tree that shows it.
has_tree() { # dir, case
  local d
  for d in "$1/$2" "$1/$2".*; do [ -d "${d}" ] && return 0; done
  return 1
}
declare -A with_cases
for entry in "${cases[@]}"; do
  IFS=$'\t' read -r id case keyword file lineno <<<"${entry}"
  [ -z "${moved[${id}]:-}" ] || continue
  with_cases[${id}]="${file}"
  if [ "${keyword}" = ASSERT ]; then
    has_tree "${arch}/healthy/${id}" "${case}" || fail "case ${id}/${case} has no tree that must pass, healthy/${id}/${case}/"
  else
    has_tree "${arch}/fixtures/${id}" "${case}" || fail "case ${id}/${case} has no tree that must fail, fixtures/${id}/${case}/"
  fi
done
for id in "${!with_cases[@]}"; do
  file="${with_cases[${id}]}"; lineno=0
  [ -d "${arch}/healthy/${id}/base" ] || fail "rule ${id} has cases and no healthy base tree, healthy/${id}/base/"
done

if [ "${failures}" -gt 0 ]; then echo "lint-adl: ${failures} problem(s)" >&2; exit 1; fi
echo "lint-adl: ${#seen_id[@]} rules (${#seen_case[@]} cases) and ${#seen_source[@]} sources in ${#files[@]} files are well formed"
