#!/usr/bin/env bash
# Rule: budget-keys-single-writer
# ADL: NEVER [budget-keys-single-writer] a key of the kubemoot_moot_budget bucket is written by anyone but its one writer: the operator writes the limits key of a namespace, the placement service writes its used key by compare and set, and nothing else writes either; removing a key when its Moot is deleted is not writing it
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the operator and the placement service, judged by grep, sed and awk.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init budget-keys-single-writer "${1:-}"

store_path='placement-service/src/main/java/ai/kubemoot/placement/NatsBudgetStore.java'
code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# file_text <path>: the production lines of one file, without the evidence prefix.
file_text() {
  grep -F "./${1}:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true
}

# files_with <path regex> <key regex>: the files whose path matches and that hold a line of the key.
files_with() {
  grep -E "^\./(${1}):" <<<"${code}" | grep -E ":[0-9]+:.*(${2})" | cut -d: -f1 | sort -u || true
}

# aliases <text> <key regex>: the names the text assigns a key expression to, joined by |.
aliases() {
  sed -nE "s/^[[:space:]]*([A-Za-z<>.]+ )*([A-Za-z_][A-Za-z0-9_]*)[[:space:]]*(:=|=)[^=].*(${2}).*/\\2/p" <<<"$1" | sort -u | paste -sd'|' -
}

# keyed_calls <text> <key regex> <verb regex>: lines that call a write verb with the key or a name assigned from it.
keyed_calls() {
  local names pattern="$2"
  names="$(aliases "$1" "$2")"
  [ -z "${names}" ] || pattern="${2}|[(+][[:space:]]*(${names})[[:space:]]*[,)+]"
  grep -E "\\.(${3})[A-Za-z]*\\(" <<<"$1" | grep -E "${pattern}" || true
}

# report_writes <path regex> <key regex> <verb regex> <case> <message>: fails the case for each keyed write.
report_writes() {
  local f hit
  while IFS= read -r f; do
    [ -n "${f}" ] || continue
    while IFS= read -r hit; do
      [ -n "${hit}" ] && arch_fail "$4" "${f#./}: $5: ${hit}"
    done <<<"$(keyed_calls "$(file_text "${f#./}")" "$2" "$3")"
  done <<<"$(files_with "$1" "$2")"
}

# operator-writes-used: operator code puts, creates or updates the key made by MootBudgetUsedKey.
# operator-deletes-used: deleting that key is allowed and is not a write, so no delete verb is looked for.
report_writes 'operator/.*\.go' 'MootBudgetUsedKey\(|MootBudgetUsedSuffix' 'Put|Create|Update' \
  operator-writes-used "the operator writes the used key"

# placement-writes-limits: placement service code writes a key that ends in .limits.
report_writes 'placement-service/.*\.java' 'LIMITS_KEY|\.limits"' 'put|create|update' \
  placement-writes-limits "the placement service writes the limits key"

# used-written-without-compare: the store writes only by create, or by update at the revision it read.
store="$(file_text "${store_path}")"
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
  while IFS= read -r line; do
    [ -n "${line}" ] || continue
    [ "$(tr -cd ',' <<<"${line}" | wc -c)" -ge 2 ] ||
      arch_fail used-written-without-compare "${store_path} updates without a revision: ${line}"
  done <<<"$(grep -E 'kv\.update\(' <<<"${store}" || true)"
fi
arch_done
