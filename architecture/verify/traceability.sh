#!/usr/bin/env bash
# Check 2 of 4: one rule, one function. Every rule checked in this repository has exactly one
# function fitness/<id>.sh and at least one violation fixture; every function names an existing rule and
# quotes its ADL headline verbatim (continuation lines joined by one space); nothing is left over. Deleting a
# function means deleting its rule. A rule with cases also needs: every case id named in its function, every tree
# named for a case of the rule (fixtures/<id>/<case>[.<variant>], healthy/<id>/base or healthy/<id>/<case>[.<variant>]
# for an ASSERT case), and every tree its healthy base plus one change: exactly one file added, removed or changed.
# Usage: verify/traceability.sh [architecture-dir]    exit 0 = traced
set -uo pipefail
dir="$(cd "${1:-$(dirname "${BASH_SOURCE[0]}")/..}" && pwd)"
failures=0
fail() { echo "TRACE $*" >&2; failures=$((failures + 1)); }

declare -A rule_line=() moved=() runtime=() cases=() case_kind=()
prev=""
# Fields joined by the unit separator, since read would merge two tabs around an empty field.
while IFS=$'\037' read -r _ _ keyword ref text; do
  if [ -n "${ref}" ] && [[ "${ref}" != */* ]]; then
    prev="${ref}"; rule_line[${prev}]="${text}"; continue
  fi
  if [[ "${ref}" == */* ]]; then
    cases[${ref%%/*}]+="${ref#*/} "; case_kind[${ref}]="${keyword}"
  elif [[ "${text}" == "CHECKED IN "* && -n "${prev}" ]]; then
    moved[${prev}]="${text#CHECKED IN }"
  elif [[ "${text}" == "RUNS IN "* && -n "${prev}" ]]; then
    runtime[${prev}]="${text#RUNS IN }"
  fi
  [[ "${ref}" == */* ]] || prev=""
done < <(awk -f "${dir}/fitness/lib/adl.awk" "${dir}"/adl/*.adl | tr '\t' '\037')

# files_of <tree>: its files, relative, sorted.
files_of() { (cd "$1" && find . -type f | LC_ALL=C sort); }

# changes <base> <tree>: how many files differ between two trees, added, removed or changed.
changes() {
  local f n=0
  while IFS= read -r f; do
    if [ ! -f "$1/${f}" ] || [ ! -f "$2/${f}" ] || ! cmp -s "$1/${f}" "$2/${f}"; then n=$((n + 1)); fi
  done < <({ files_of "$1"; files_of "$2"; } | LC_ALL=C sort -u)
  echo "${n}"
}

# check_tree <rule> <fixtures|healthy> <tree>: the tree is named for a case of its rule and is the base plus one change.
check_tree() {
  local rule="$1" kind="$2" tree="$3" name case k n
  name="$(basename "${tree}")"
  [ "${kind}/${name}" = healthy/base ] && return 0
  case="${name%%.*}"
  k="${case_kind[${rule}/${case}]:-}"
  if [ -z "${k}" ]; then fail "${kind}/${rule}/${name} is named for no case of ${rule} (a tree is <case> or <case>.<variant>)"; return; fi
  if [ "${kind}" = healthy ] && [ "${k}" != ASSERT ]; then fail "healthy/${rule}/${name} shows the ${k} case ${case}; a tree that must pass shows an ASSERT case"; fi
  [ ! -f "${tree}/setup.sh" ] && [ -d "${dir}/healthy/${rule}/base" ] || return 0
  n="$(changes "${dir}/healthy/${rule}/base" "${tree}")"
  [ "${n}" -eq 1 ] || fail "${kind}/${rule}/${name} differs from healthy/${rule}/base in ${n} files; a tree is the base plus one change"
}

# check_cases <rule>: the function names every case, and every tree of the rule is traced to a case.
# The case match reads all its input (no grep -q): under pipefail an early exit can break the pipe and fail a named case.
check_cases() {
  local rule="$1" c kind t
  for c in ${cases[${rule}]}; do
    if [ -f "${dir}/fitness/${rule}.sh" ] && ! grep -v '^# ADL: ' "${dir}/fitness/${rule}.sh" | grep -E "(^|[^a-z0-9-])${c}([^a-z0-9-]|\$)" >/dev/null; then
      fail "fitness/${rule}.sh never names case ${c} of its rule"
    fi
  done
  for kind in fixtures healthy; do
    for t in "${dir}/${kind}/${rule}"/*/; do
      [ -d "${t}" ] && check_tree "${rule}" "${kind}" "${t%/}"
    done
  done
}

declare -A has_fn=()
for fn in "${dir}"/fitness/*.sh; do
  base="$(basename "${fn}" .sh)"
  rule="$(sed -n 's/^# Rule: //p' "${fn}")"
  quote="$(sed -n 's/^# ADL: //p' "${fn}")"
  [ "$(grep -c '^# Rule: ' "${fn}")" -eq 1 ] || { fail "fitness/${base}.sh must name exactly one rule on a '# Rule: <id>' line"; continue; }
  [ "${rule}" = "${base}" ] || fail "fitness/${base}.sh names rule '${rule}'; the file is named for its rule"
  if [ -z "${rule_line[${rule}]:-}" ]; then fail "fitness/${base}.sh names rule '${rule}', which is not in adl/"; continue; fi
  [ -z "${moved[${rule}]:-}" ] || fail "rule ${rule} is checked in ${moved[${rule}]}, so it has no function here"
  [ "${quote}" = "${rule_line[${rule}]}" ] || fail "fitness/${base}.sh does not quote the ADL line of ${rule} verbatim (regenerate it)"
  has_fn[${rule}]=1
done

for rule in "${!rule_line[@]}"; do
  [ -n "${moved[${rule}]:-}" ] && continue
  [ -n "${has_fn[${rule}]:-}" ] || fail "rule ${rule} has no fitness function fitness/${rule}.sh"
  if [ -n "${runtime[${rule}]:-}" ]; then
    # The function names the recordings it reads on a '# Recordings: a.json b.json' line; each must be there.
    names="$(sed -n 's/^# Recordings: //p' "${dir}/fitness/${rule}.sh" 2>/dev/null)"
    if [ -z "${names}" ]; then
      fail "runtime rule ${rule}: fitness/${rule}.sh must name its recordings on a '# Recordings: a.json b.json' line"
    fi
    for name in ${names}; do
      [ -s "${dir}/healthy/${rule}/${name}" ] || fail "runtime rule ${rule} has no healthy recording healthy/${rule}/${name} (named by its function)"
    done
    grep -q '^# Tier: runtime' "${dir}/fitness/${rule}.sh" 2>/dev/null || fail "runtime rule ${rule}: fitness/${rule}.sh must say '# Tier: runtime' so pull request runs skip the cluster"
  elif grep -q '^# Tier: runtime' "${dir}/fitness/${rule}.sh" 2>/dev/null; then
    fail "fitness/${rule}.sh says '# Tier: runtime' but the rule has no RUNS IN line in adl/"
  fi
  trees=("${dir}/fixtures/${rule}"/*/)
  [ -d "${trees[0]:-}" ] || fail "rule ${rule} has no violation fixture under fixtures/${rule}/<case>/"
  [ -z "${cases[${rule}]:-}" ] || check_cases "${rule}"
done
for d in "${dir}"/fixtures/*/; do
  [ -d "${d}" ] || continue
  rule="$(basename "${d}")"
  if [ -z "${rule_line[${rule}]:-}" ] || [ -n "${moved[${rule}]:-}" ]; then
    fail "fixtures/${rule} belongs to no rule checked here"
  fi
done

if [ "${failures}" -gt 0 ]; then echo "traceability: ${failures} problem(s)" >&2; exit 1; fi
echo "traceability: ${#has_fn[@]} rules, each with one function and a fixture; ${#moved[@]} checked in another repository, ${#runtime[@]} runtime"
