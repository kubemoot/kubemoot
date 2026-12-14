#!/usr/bin/env bash
# Rule: zero-trust-live
# ADL: ASSERT [zero-trust-live] a listener that the operator creates is identified, or a known gap that names its card
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Tier: runtime. Engine: arch_read_cluster (kubectl) and jq. With no argument it reads the cluster the current kubectl context
# points at; with a directory it reads the recording there (services.json and deployments.json), which is how the violation fixtures
# run offline. The ADL reader of the library (arch_statements) reads the identified listeners, the known gaps and the probe-only listeners.
# Recordings: services.json deployments.json
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
# A recording directory is made absolute before arch_init changes into the repository.
src="${1:-}"
[[ -z "${src}" ]] || src="$(cd "${src}" 2>/dev/null && pwd)" || src="/nonexistent-recording-dir"
arch_init zero-trust-live ""
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT

# zero-trust-live/unreadable: a list that is missing, empty or not JSON means nothing was checked, and the other case is not judged.
load() { # <name>: the list into ${work}/<name>.json
  arch_read_cluster "${src}" "$1" "$1" -A >"${work}/$1.json" ||
    arch_fail unreadable "the $1 list is missing, empty or not JSON in ${src:-the cluster}, so nothing can be checked"
}
load services
load deployments

# operator_listeners: one "<component> <port name or number>" per line for the Service ports that the operator creates and the
# container ports of the Deployments it creates that one of those Services selects. The component is the component label of the
# object, or agent for the Service of an agent; an object the operator did not create is not read.
operator_listeners() {
  jq -nr --slurpfile services "${work}/services.json" --slurpfile deployments "${work}/deployments.json" '
    def ours: select(.metadata.labels["app.kubernetes.io/managed-by"] == "kubemoot-operator");
    def component: (.metadata.labels // {}) as $l
      | $l["app.kubernetes.io/component"] // (if $l["kubemoot.ai/agent"] != null then "agent" else "unlabelled" end);
    def portname: (.name // (.port // .containerPort | tostring));
    [ $services[0].items[] | ours ] as $svcs
    | ( [ $svcs[] | component as $c | (.spec.ports // [])[] | "\($c) \(portname)" ]
      + [ $deployments[0].items[] | ours
          | (.spec.template.metadata.labels // {}) as $labels
          | select(any($svcs[]; ((.spec.selector // {}) | to_entries) as $sel
              | ($sel | length) > 0 and ($sel | all(. as $e | $labels[$e.key] == $e.value))))
          | component as $c | (.spec.template.spec.containers // [])[] | (.ports // [])[] | "\($c) \(portname)" ] )
    | unique[]'
}

# statements_of_tree: the ADL statements of the architecture directory of the recording when it holds one, and of this repository otherwise.
statements_of_tree() {
  local dir="${src}/architecture/adl"
  [[ -n "${src}" && -d "${dir}" ]] || dir="${ARCH_DIR}/adl"
  awk -f "${ARCH_DIR}/fitness/lib/adl.awk" "${dir}"/*.adl
}

# declared <kind>: the words the ADL declares after "ports" for a kind of definition (IDENTIFIED, GAP or PROBE), one
# "<component> <word>" per line.
declared() {
  statements_of_tree | awk -F'\t' -v kind="DEFINE $1 " '
    $4 == "" && index($5, kind) == 1 {
      line = substr($5, length(kind) + 1)
      split(line, parts, " AS ")
      ports = parts[2]
      sub(/:.*/, "", ports)
      n = split(ports, words, " ")
      for (i = 2; i <= n; i++) print parts[1] " " words[i]
    }'
}

# zero-trust-live/lists-empty: a reader that finds no identified listener would make every verdict misleading, and the other cases are not judged.
identified="$(declared IDENTIFIED)"
if [[ "${FAILURES}" -eq 0 && -z "${identified}" ]]; then
  arch_fail lists-empty "the identified listeners read empty, so the lists of adl/security.adl are not being read"
fi

# zero-trust-live/no-operator-service: a list that holds no Service the operator created leaves nothing to judge.
if [[ "${FAILURES}" -eq 0 ]]; then
  count="$(jq -r '[.items[] | select(.metadata.labels["app.kubernetes.io/managed-by"] == "kubemoot-operator")] | length' "${work}/services.json")" ||
    arch_fail unreadable "the services list is not readable JSON (jq said the above)"
  [[ "${count:-0}" -gt 0 ]] || arch_fail no-operator-service "the services list holds no Service that the operator created, so there is nothing to judge"
fi

# zero-trust-live/unclassified-operator-listener. A listener in the identified listeners, the known gaps or the probe-only
# listeners is allowed (zero-trust-live/listed-listener): it is what the comparison leaves out.
if [[ "${FAILURES}" -eq 0 ]]; then
  listeners="$(operator_listeners)" || arch_fail unreadable "the recordings are not readable JSON (jq said the above)"
  known="$(declared IDENTIFIED; declared GAP; declared PROBE)"
  unclassified="$(grep -vxF -f <(printf '%s\n' "${known}") <<<"${listeners}" || true)"
  while IFS= read -r listener; do
    [[ -z "${listener}" ]] || arch_fail unclassified-operator-listener "${listener% *} port ${listener##* } is created by the operator and is in none of the identified listeners, the known gaps and the probe-only listeners of adl/security.adl"
  done <<<"${unclassified}"
fi
arch_done
