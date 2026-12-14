#!/usr/bin/env bash
# Rule: model-changes-reach-agents
# ADL: ASSERT [model-changes-reach-agents] a Model that is edited, finishes a pull or changes in the catalog is carried to the Agents bound to it: the Agent controller watches Models and its handler enqueues the Agents of the Model's namespace, the predicate passes a change of the Model's spec, labels, readiness and deletion, and a Model written without a tag is the model its server lists as latest because every comparison of a model name goes through SameModel, which compares by NormalizeModelName
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: awk over the bodies of the named Go functions and over the Model watch of SetupWithManager, read through arch_read_production_code and judged with grep; a tree missing one of the four files fails nothing-read alone.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init model-changes-reach-agents "${1:-}"
agent=operator/internal/controller/agent_controller.go
propagation=operator/internal/controller/model_propagation.go
reconciler=operator/internal/controller/model_controller.go
names=operator/api/v1alpha1/modelserver_types.go
code=""
BODY=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# file_lines <path>: the non-comment lines of one production file, without the path and line prefix.
file_lines() { awk -v p="./$1:" 'index($0, p) == 1' <<<"${code}" | sed -E 's/^[^:]*:[0-9]+://'; }

# body_of <path> <func>: the function or method of that name, from its signature to the closing brace at column 0.
body_of() {
  file_lines "$1" | awk -v n="$2" '$0 ~ ("^func ([(][^)]*[)] )?" n "[(]") { on = 1 } on { print } on && /^}/ { on = 0 }'
}

# need <case> <path> <func>: sets BODY, or fails the case naming what is missing and returns 1.
need() {
  BODY="$(body_of "$2" "$3")"
  [ -n "${BODY}" ] && return 0
  if [ -z "$(file_lines "$2")" ]; then
    arch_fail "$1" "$2 is missing, so $3 cannot be checked"
  else
    arch_fail "$1" "$2 has no function $3, so nothing can be checked"
  fi
  return 1
}

# model_watch: the text of the Watches call whose kind is the Model, on one line (its handler and predicate may follow the kind
# on later lines). Empty when SetupWithManager has none.
model_watch() {
  tr '\n' ' ' <<<"$1" | sed 's/Watches(/\nWatches(/g' | grep -E '^Watches\([[:space:]]*&[A-Za-z0-9_.]*Model\{\}' | head -n 1 || true
}

# no-model-watch (and the allowance watch-anywhere: the Model watch may stand anywhere in SetupWithManager)
# Sets WATCH for the cases that judge the watch; those cases are skipped when there is none.
WATCH=""
check_watch() {
  need no-model-watch "${agent}" SetupWithManager || return 0
  WATCH="$(model_watch "${BODY}")"
  [ -n "${WATCH}" ] || arch_fail no-model-watch "SetupWithManager in ${agent} has no Watches on the Model kind"
}

# wrong-handler
check_handler() {
  grep -qE 'enqueueNamespaceAgents[[:space:]]*(\[[^]]*\])?[[:space:]]*\(' <<<"${WATCH}" ||
    arch_fail wrong-handler "the Model watch in ${agent} does not use enqueueNamespaceAgents as its handler"
}

# wrong-predicate: the Model watch carries one WithPredicates option, and its one argument is modelBindingChanged alone.
check_predicate() {
  local options
  options="$(grep -oE 'WithPredicates[[:space:]]*\(' <<<"${WATCH}" | wc -l)"
  if [ "${options}" -ne 1 ]; then
    arch_fail wrong-predicate "the Model watch in ${agent} has ${options} WithPredicates options, and wants exactly one"
    return 0
  fi
  grep -qE 'WithPredicates[[:space:]]*\([[:space:]]*modelBindingChanged[[:space:]]*\([[:space:]]*\)[[:space:]]*\)' <<<"${WATCH}" ||
    arch_fail wrong-predicate "the Model watch in ${agent} is given a predicate other than modelBindingChanged alone"
}

# predicate-drops-change
check_predicate_body() {
  local part
  need predicate-drops-change "${propagation}" modelBindingChanged || return 0
  for part in 'Spec' 'Labels' 'Status\.Ready' 'DeletionTimestamp'; do
    grep -qE "${part}" <<<"${BODY}" ||
      arch_fail predicate-drops-change "modelBindingChanged in ${propagation} no longer compares the Model's ${part//\\/}"
  done
}

# raw-name-compare
check_raw_compare() {
  local fn hits
  for fn in getOllamaModelInfo isModelLoaded; do
    need raw-name-compare "${reconciler}" "${fn}" || continue
    hits="$(sed -E 's/[!=]= nil//g' <<<"${BODY}" | grep -E '(==|!=|EqualFold)' | grep -iE 'name' || true)"
    [ -z "${hits}" ] || arch_fail raw-name-compare "${fn} in ${reconciler} compares a model name without SameModel: $(head -n 1 <<<"${hits}" | sed -E 's/^[[:space:]]+//')"
  done
}

# same-model-not-normalized
check_same_model() {
  local count
  need same-model-not-normalized "${names}" SameModel || return 0
  count="$(grep -o 'NormalizeModelName' <<<"${BODY}" | wc -l)"
  [ "${count}" -ge 2 ] || arch_fail same-model-not-normalized "SameModel in ${names} does not pass both names through NormalizeModelName"
}

# untagged-not-latest
check_untagged() {
  need untagged-not-latest "${names}" NormalizeModelName || return 0
  grep -q 'latest' <<<"${BODY}" || arch_fail untagged-not-latest "NormalizeModelName in ${names} does not give a name without a tag the tag latest"
}

# nothing-read: a tree without one of the four files was not checked; no other case is judged.
check_nothing_read() {
  local f missing=0
  for f in "${agent}" "${propagation}" "${reconciler}" "${names}"; do
    [ -n "$(file_lines "${f}")" ] && continue
    arch_fail nothing-read "${f} is missing or holds no code, so nothing was checked"
    missing=1
  done
  return "${missing}"
}

check_nothing_read || arch_done
check_watch
if [ -n "${WATCH}" ]; then
  check_handler
  check_predicate
fi
check_predicate_body
check_raw_compare
check_same_model
check_untagged
arch_done
