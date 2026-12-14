#!/usr/bin/env bash
# Rule: budget-keys-single-writer
# ADL: NEVER [budget-keys-single-writer] a key of the kubemoot_moot_budget bucket is written by anyone but its one writer: the operator writes the limits key of a namespace, the placement service writes its used key by compare and set, and nothing else writes either
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the operator, the placement service and NatsBudgetStore, judged by sed, awk and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init budget-keys-single-writer "${1:-}"

store_path='placement-service/src/main/java/ai/kubemoot/placement/NatsBudgetStore.java'

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# file_text <evidence> <path>: the lines of one file, without the evidence prefix.
file_text() {
  grep -F "./${2}:" <<<"${1}" | sed -E 's/^[^:]+:[0-9]+://' || true
}

# key_vars <text> <key regex>: the names the text assigns a key expression to (a constant or a variable).
key_vars() {
  sed -nE "s/^[[:space:]]*([A-Za-z<>.]+ )*([A-Za-z_][A-Za-z0-9_]*)[[:space:]]*(:=|=)[^=].*(${2}).*/\\2/p" <<<"$1" | sort -u | paste -sd'|' -
}

# keyed_writes <text> <key regex> <verb regex>: the lines that call a write verb with the key expression or a name assigned from it.
keyed_writes() {
  local names pattern
  names="$(key_vars "$1" "$2")"
  pattern="$2"
  [ -z "${names}" ] || pattern="${2}|[(+][[:space:]]*(${names})[[:space:]]*[,)+]"
  grep -E "\\.(${3})[A-Za-z]*\\(" <<<"$1" | grep -E "${pattern}" || true
}

# scoped_files <evidence> <path regex> <key regex>: the distinct files whose path matches and that hold a line of the key.
scoped_files() {
  grep -E "^\./(${2}):" <<<"$1" | grep -E ":[0-9]+:.*(${3})" | cut -d: -f1 | sort -u
}

# writes_in <evidence> <path regex> <key regex> <verb regex> <case> <message>: fails the case for each keyed write in a matching file.
writes_in() {
  local f hit
  while IFS= read -r f; do
    [ -n "${f}" ] || continue
    while IFS= read -r hit; do
      [ -n "${hit}" ] && arch_fail "$5" "${f#./}: $6: ${hit}"
    done <<<"$(keyed_writes "$(file_text "$1" "${f#./}")" "$3" "$4")"
  done <<<"$(scoped_files "$1" "$2" "$3")"
}

# operator-writes-used: operator code puts, creates or updates the key made by MootBudgetUsedKey.
# operator-deletes-used: deleting that key (DeleteUsed, a delete) is allowed and is not a write, so no verb of a delete is looked for.
writes_in "${code}" 'operator/.*\.go' 'MootBudgetUsedKey\(|MootBudgetUsedSuffix' 'Put|Create|Update' \
  operator-writes-used "the operator writes the used key"

# placement-writes-limits: placement service code writes a key that ends in .limits.
writes_in "${code}" 'placement-service/.*\.java' 'LIMITS_KEY|\.limits"' 'put|create|update' \
  placement-writes-limits "the placement service writes the limits key"

# used-written-without-compare: NatsBudgetStore writes only with create, or with update at a revision.
store="$(file_text "${code}" "${store_path}")"
if [ -z "${store}" ]; then
  arch_fail used-written-without-compare "${store_path} is not in the tree, so its writes cannot be checked"
else
  calls="$(grep -oE '(^|[^A-Za-z_.])kv\.[A-Za-z]+\(' <<<"${store}" | sed -E 's/^[^k]*kv\.//; s/\($//' | sort -u || true)"
  for call in ${calls}; do
    case "${call}" in
      get | create | update) ;;
      *) arch_fail used-written-without-compare "${store_path} calls kv.${call}, and a write is only create or update at a revision" ;;
    esac
  done
  updates="$(grep -E 'kv\.update\(' <<<"${store}" || true)"
  while IFS= read -r line; do
    [ -n "${line}" ] || continue
    [ "$(tr -cd ',' <<<"${line}" | wc -c)" -ge 2 ] ||
      arch_fail used-written-without-compare "${store_path} updates without a revision: ${line}"
  done <<<"${updates}"
fi
arch_done
