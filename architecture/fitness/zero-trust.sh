#!/usr/bin/env bash
# Rule: zero-trust
# ADL: NEVER [zero-trust] a listener admits a caller on network position alone
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_rendered_chart (helm template, or the recorded rendered.yaml), yq and jq list the listeners; the ADL reader of the library (arch_statements) reads the identified listeners and the known gaps.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init zero-trust "${1:-}"

# listeners_of_render: the listeners of a render on stdin, one "<component> <port>" per line. A listener is a port of a
# Service, or a container port of a Deployment, StatefulSet or DaemonSet whose pods a Service selects. The component is
# the object's name without its release name (its app.kubernetes.io/instance label) in front.
listeners_of_render() {
  yq -N -o=json '.' | jq -rs '
    def component: (.metadata.labels["app.kubernetes.io/instance"] // "") as $r
      | .metadata.name | if $r != "" then ltrimstr($r + "-") else . end;
    def selects($labels): ((.spec.selector // {}) | to_entries) as $sel
      | ($sel | length) > 0 and ($sel | all(. as $e | $labels[$e.key] == $e.value));
    [ .[] | select(type == "object") ] as $docs
    | [ $docs[] | select(.kind == "Service") ] as $services
    | ( [ $services[] | component as $n | (.spec.ports // [])[] | "\($n) \(.port)" ]
      + [ $docs[] | select(.kind == "Deployment" or .kind == "StatefulSet" or .kind == "DaemonSet")
          | (.spec.template.metadata.labels // {}) as $labels | component as $n
          | select(any($services[]; selects($labels)))
          | (.spec.template.spec.containers // [])[] | (.ports // [])[] | select(.containerPort != null)
          | "\($n) \(.containerPort)" ] )
    | unique[]'
}

# render_flags <chart>: the helm flags that turn on the chart's optional listeners, one per line.
render_flags() {
  case "$1" in
    operator/*) printf '%s\n' --set reportsAPI.enabled=true --set notifications.receiverMock.enabled=true ;;
    vllm/*) printf '%s\n' -f "$1/examples/two-models.yaml" ;;
    *) ;;
  esac
}

# charts_of_rule: the paths of the rule's DEFINE CHART lines.
charts_of_rule() {
  arch_statements | awk -F'\t' '$4 == "" && $5 ~ /^DEFINE CHART / { sub(/^.* AS /, "", $5); print $5 }'
}

# all_listeners: renders every chart of the rule, or reads the recorded render. Sets LISTENERS (the listeners of the charts that
# rendered, sorted), RENDERED (how many rendered) and UNRENDERABLE (the charts that are in the tree and did not render).
all_listeners() {
  local chart flags flaglines flag render charts found=""
  RENDERED=0
  UNRENDERABLE=""
  charts="$(charts_of_rule)"
  while IFS= read -r chart; do
    flags=()
    flaglines="$(render_flags "${chart}")"
    while IFS= read -r flag; do
      [[ -z "${flag}" ]] || flags+=("${flag}")
    done <<<"${flaglines}"
    if render="$(arch_read_rendered_chart "${chart}" "${flags[@]}")"; then
      RENDERED=$((RENDERED + 1))
      found+="$(listeners_of_render <<<"${render}")"$'\n'
    elif [[ -f "${chart}/Chart.yaml" ]]; then
      UNRENDERABLE+="${chart} "
    fi
  done <<<"${charts}"
  LISTENERS="$(sort -u <<<"${found}")"
}

# statements_of_tree: the ADL statements of the architecture directory of the tree when it holds one, and of this repository otherwise.
statements_of_tree() {
  local dir="${ROOT}/architecture/adl"
  [[ -d "${dir}" ]] || dir="${ARCH_DIR}/adl"
  awk -f "${ARCH_DIR}/fitness/lib/adl.awk" "${dir}"/*.adl
}

# declared <kind>: the ports the ADL declares for a kind of definition (IDENTIFIED, GAP or PROBE), one "<component> <port>" per line.
declared() {
  statements_of_tree | awk -F'\t' -v kind="DEFINE $1 " '
    $4 == "" && index($5, kind) == 1 {
      line = substr($5, length(kind) + 1)
      split(line, parts, " AS ")
      component = parts[1]
      ports = parts[2]
      sub(/:.*/, "", ports)
      n = split(ports, words, " ")
      for (i = 1; i <= n; i++) if (words[i] ~ /^[0-9]+$/) print component " " words[i]
    }'
}

# unclassified_listeners <listeners>: the listeners that are in none of the identified listeners, the known gaps and the probe-only listeners.
unclassified_listeners() {
  local known
  known="$(declared IDENTIFIED; declared GAP; declared PROBE)"
  grep -vxF -f <(printf '%s\n' "${known}") <<<"$1" || true
}

# zero-trust/lists-empty: a reader that finds no identified listener would make every verdict misleading, and the other cases are not judged.
identified="$(declared IDENTIFIED)"
if [[ -z "${identified}" ]]; then
  arch_fail lists-empty "the identified listeners read empty, so the lists of adl/security.adl are not being read"
  arch_done
fi

# zero-trust/unrenderable and zero-trust/nothing-read: a chart in the tree that does not render was not checked, and a tree that renders
# no chart checked nothing.
all_listeners
for chart in ${UNRENDERABLE}; do
  arch_fail unrenderable "${chart} does not render, so it was not checked"
done
if [[ "${RENDERED}" -eq 0 ]]; then
  [[ -n "${UNRENDERABLE}" ]] || arch_fail nothing-read "the tree renders no chart: it has neither a rendered.yaml nor a chart of the rule"
  arch_done
fi

# zero-trust/unclassified-listener. A listener in the identified listeners is allowed (zero-trust/identified), a listener in the
# known gaps is allowed while its card is open (zero-trust/known-gap), and a port in the probe-only listeners is allowed without
# authentication (zero-trust/probe-only): all three are what unclassified_listeners leaves out.
unclassified="$(unclassified_listeners "${LISTENERS}")"
while IFS= read -r listener; do
  [[ -z "${listener}" ]] || arch_fail unclassified-listener "${listener% *} port ${listener##* } is a listener in none of the identified listeners, the known gaps and the probe-only listeners of adl/security.adl"
done <<<"${unclassified}"
arch_done
