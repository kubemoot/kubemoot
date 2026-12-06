#!/usr/bin/env bash
# Check 2 of 4: one rule, one fitness function. Every rule checked in this repository has exactly one
# function fitness/<id>.sh and at least one violation fixture; every function names an existing rule and
# quotes its ADL line verbatim; nothing is left over. Deleting a function means deleting its rule.
# Usage: verify/traceability.sh [architecture-dir]    exit 0 = traced
set -uo pipefail
dir="$(cd "${1:-$(dirname "${BASH_SOURCE[0]}")/..}" && pwd)"
failures=0
fail() { echo "TRACE $*" >&2; failures=$((failures + 1)); }

declare -A rule_line moved runtime
prev=""
for f in "${dir}"/adl/*.adl; do
  while IFS= read -r line || [ -n "${line}" ]; do
    if [[ "${line}" =~ ^(ASSERT|NEVER|WHEN)\ \[([a-z0-9-]+)\] ]]; then
      prev="${BASH_REMATCH[2]}"; rule_line[${prev}]="${line}"
    elif [[ "${line}" == "CHECKED IN "* && -n "${prev}" ]]; then
      moved[${prev}]="${line#CHECKED IN }"; prev=""
    elif [[ "${line}" == "RUNS IN "* && -n "${prev}" ]]; then
      runtime[${prev}]="${line#RUNS IN }"; prev=""
    else
      prev=""
    fi
  done <"${f}"
done

declare -A has_fn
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
  cases=("${dir}/fixtures/${rule}"/*/)
  [ -d "${cases[0]:-}" ] || fail "rule ${rule} has no violation fixture under fixtures/${rule}/<case>/"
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
