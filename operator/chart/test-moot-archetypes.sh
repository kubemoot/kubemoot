#!/usr/bin/env bash
# Render test for the archetypes the operator chart ships. Each is a directory of archetypes/ in markdown:
# the frontmatter of its ARCHETYPE.md becomes the spec of the cluster-scoped resource, and every markdown
# file becomes a PromptModule labelled with its layer, its archetype and, for a role file, its role.
#
# MootArchetype commons coordinates a Moot's crews: a recruit block, and the files asking-a-crew.md and
# asking-for-help.md. CrewArchetype panel coordinates a crew's agents: ratification off (it is opt-in), the
# signal kinds the runtime understands each with a meaning, one clarifying-question round (started by a
# question or a concern that names the agent it doubts), the generalists-first review order, the roles
# coordinator, tooler, analyst and researcher, participation.md, and the coordinator's opening.md,
# decision.md and synthesis.md. consent-3 and consent-3-unratified are gone. The CRDs are in crds/, which a
# Flux upgrade (crds: CreateReplace) applies; Helm alone never upgrades crds/, so the CRD must be there to
# be applied. No webhook that sees chart-created objects reaches them: the PromptModule webhook skips
# kubemoot.ai/internal=true with a matchConditions expression, never an objectSelector.
# Needs helm and yq. Run from anywhere: operator/chart/test-moot-archetypes.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
out="$(helm template kubemoot-operator "$chart" --namespace kubemoot)"
# yq prints an empty array for each document an array expression skips: keep the last real line.
spec() { yq -N -o=json -I=0 "select(.kind == \"$1\" and .metadata.name == \"$2\") | .spec | $3" <<<"$out" | sed '/^\[\]$/d;/^$/d' | tail -n1; }
modules() { yq -N -o=json -I=0 "select(.kind == \"PromptModule\" and .metadata.labels[\"kubemoot.ai/layer\"] == \"$1\") | [.spec.file, (.metadata.labels[\"kubemoot.ai/role\"] // \"\")] | join(\":\")" <<<"$out" | tr -d '"' | grep -v '^$' | sort | paste -sd, -; }

# the retired names
[ -z "$(yq -N 'select(.kind == "MootArchetype" and (.metadata.name == "consent-3" or .metadata.name == "consent-3-unratified")) | .metadata.name' <<<"$out")" ] \
  || fail "consent-3 and consent-3-unratified are gone: panel and commons replace them"

# MootArchetype commons
[ -n "$(spec MootArchetype commons '.recruit')" ] || fail "MootArchetype commons did not render"
[ "$(spec MootArchetype commons '.recruit')" = '{"maxPerDiscussion":1,"scope":"agent"}' ] || fail "commons must allow a seat and one request"
[ "$(spec MootArchetype commons '.phases // "none"')" = '"none"' ] || fail "a MootArchetype holds no discussion mechanics"
[ "$(modules moot-archetype)" = "asking-a-crew.md:,asking-for-help.md:,moot-archetype-commons.md:" ] \
  || fail "commons files wrong: $(modules moot-archetype)"

# CrewArchetype panel
[ -n "$(spec CrewArchetype panel '.phases')" ] || fail "CrewArchetype panel did not render"
[ "$(spec CrewArchetype panel '.ratify')" = '{"enabled":false}' ] || fail "panel must set ratify.enabled false"
[ "$(spec CrewArchetype panel '[.roles[].name]')" = '["coordinator","tooler","analyst","researcher"]' ] || fail "panel must declare its four roles"
[ "$(modules crew-archetype)" = "crew-archetype-panel.md:,decision.md:coordinator,opening.md:coordinator,participation.md:,synthesis.md:coordinator" ] \
  || fail "panel files wrong: $(modules crew-archetype)"
# what reaches the table: only findings and shown results support a claim, and the signal texts say what is posted
synthesis="$(yq -N 'select(.kind == "PromptModule" and .spec.file == "synthesis.md" and .metadata.labels["kubemoot.ai/role"] == "coordinator") | .spec.content' <<<"$out")"
said() { case "$1" in *"$2"*) ;; *) fail "$3 must say: $2";; esac; }
said "$synthesis" "ASSERT only what a finding or a shown result holds supports a claim, and an agreement adds none" synthesis.md
said "$out" "what you write beside this call is posted with it, except where your tools' output is posted raw, without stored files: then only that output is posted." signal-tool.md
said "$out" "your verdict is recorded; do not signal again, write your answer now: only what is new, and do not repeat what you already wrote" signal-tool.md
signals="$(spec CrewArchetype panel '.signals')"
of_signals() { yq -p=json -o=json -I=0 "$1" <<<"$signals"; }
want_kinds='["agree","concern","question","stand_aside","tool_gap","no_data","block"]'
[ "$(of_signals '[.[].name]')" = "$want_kinds" ] || fail "panel must declare the kinds $want_kinds"
[ "$(of_signals '[.[] | select((.meaning // "") == "")] | length')" = "0" ] || fail "every panel signal needs a meaning"
[ "$(of_signals '.[] | select(.name == "question") | [.terminal, .addressed]')" = '[false,true]' ] \
  || fail "question must be addressed and not terminal"
[ "$(of_signals '.[] | select(.name == "concern") | [(.terminal // true), .addressed, .startsRecheck]')" = '[true,true,true]' ] \
  || fail "concern must be addressed and start the named agent's recheck"
[ "$(of_signals '[.[] | select(.startsRecheck == true) | .name]')" = '["concern"]' ] \
  || fail "only concern starts a recheck besides the question round itself"
[ "$(spec CrewArchetype panel '.recheck.maxRounds')" = "1" ] || fail "panel must allow one recheck round"
[ "$(spec CrewArchetype panel '.review.order')" = '"generalistsFirst"' ] || fail "panel must review generalistsFirst"
[ "$(spec CrewArchetype panel '.stateMachine.transitions[0].on')" = '"all-triaged"' ] || fail "the state machine's \"on\" key must stay a string key"
[ "$(spec CrewArchetype panel '.review.when')" = '"never"' ] || fail "panel must ship with review.when never"
out_unset="$(helm template kubemoot-operator "$chart" --namespace kubemoot --set archetypes.panel.review.when=)"
[ "$(yq -N -o=json -I=0 'select(.kind == "CrewArchetype" and .metadata.name == "panel") | .spec.review.when // "absent"' <<<"$out_unset")" = '"absent"' ] \
  || fail "an empty archetypes.panel.review.when must leave review.when unset (the CRD's absent means always)"
out_when="$(helm template kubemoot-operator "$chart" --namespace kubemoot --set archetypes.panel.review.when=disagreement)"
[ "$(yq -N -o=json -I=0 'select(.kind == "CrewArchetype" and .metadata.name == "panel") | .spec.review.when' <<<"$out_when")" = '"disagreement"' ] \
  || fail "archetypes.panel.review.when must set panel review.when"

# every chart-made archetype object is internal, and every file lives in the release namespace
[ -z "$(yq -N 'select((.kind == "MootArchetype" or .kind == "CrewArchetype") and .metadata.labels["kubemoot.ai/internal"] != "true") | .metadata.name' <<<"$out")" ] \
  || fail "the chart's archetypes must carry kubemoot.ai/internal=true"
[ -z "$(yq -N 'select(.kind == "PromptModule" and .metadata.labels["kubemoot.ai/archetype"] != null and (.metadata.namespace != "kubemoot" or .metadata.labels["kubemoot.ai/internal"] != "true")) | .metadata.name' <<<"$out")" ] \
  || fail "archetype PromptModules must be internal and in the release namespace"

# the file the agent runtime reads by name stays a base file
[ -n "$(yq -N 'select(.kind == "PromptModule" and .spec.file == "careful-worker.md" and .metadata.labels["kubemoot.ai/layer"] == "base") | .metadata.name' <<<"$out")" ] \
  || fail "careful-worker.md must join the base layer"

# the defaults reach the operator
env_of() { yq -N "select(.kind == \"Deployment\" and .metadata.name == \"kubemoot-operator\") | .spec.template.spec.containers[0].env[] | select(.name == \"$1\") | .value" <<<"$2"; }
[ "$(env_of KUBEMOOT_DEFAULT_MOOT_ARCHETYPE "$out")" = "commons" ] || fail "the operator must get the default MootArchetype commons"
[ "$(env_of KUBEMOOT_DEFAULT_CREW_ARCHETYPE "$out")" = "panel" ] || fail "the operator must get the default CrewArchetype panel"
out_default="$(helm template kubemoot-operator "$chart" --namespace kubemoot --set archetypes.defaultCrew=ballot --set archetypes.defaultMoot=town)"
[ "$(env_of KUBEMOOT_DEFAULT_CREW_ARCHETYPE "$out_default")" = "ballot" ] || fail "archetypes.defaultCrew must reach the operator"
[ "$(env_of KUBEMOOT_DEFAULT_MOOT_ARCHETYPE "$out_default")" = "town" ] || fail "archetypes.defaultMoot must reach the operator"

# a Helm upgrade from a release without these kinds needs their CRDs, which only crds/ carries
for crd in crewarchetypes mootarchetypes; do
  [ -s "$chart/crds/kubemoot.ai_$crd.yaml" ] || fail "crds/ lacks the $crd CRD, which an upgrade must apply"
done
grep -q '^  scope: Cluster' "$chart/crds/kubemoot.ai_crewarchetypes.yaml" || fail "CrewArchetype is cluster scoped"

# the webhooks that see chart-created objects skip the internal label on the new object
hook="$(yq -N 'select(.kind == "ValidatingWebhookConfiguration") | .webhooks[] | select(.name == "vpromptmodule.kubemoot.ai")' <<<"$(helm template kubemoot-operator "$chart" --namespace kubemoot --set webhook.enabled=true)")"
[ -n "$hook" ] || fail "the PromptModule webhook did not render"
case "$(yq '.matchConditions[0].expression' <<<"$hook")" in *"'kubemoot.ai/internal'"*"object.metadata.labels"*) ;; *) fail "the PromptModule webhook must skip kubemoot.ai/internal=true with a matchConditions expression";; esac
[ "$(yq '.objectSelector // "none"' <<<"$hook")" = "none" ] || fail "no webhook that sees chart-created objects may use an objectSelector: it also matches the old object on UPDATE"
# Every behavior file names only signals its archetype declares. The PromptModule webhook skips what the chart
# renders (kubemoot.ai/internal=true), so this render-time check stands where the webhook does not reach; the
# operator also reports UndeclaredSignal on the archetype's status for an archetype chart installed elsewhere.
# check_signals RENDERED prints one line per file that names a signal its archetype does not declare.
check_signals() {
  local rendered="$1" row layer arch file content declared named sig
  while IFS= read -r row; do
    layer="$(jq -r '.layer' <<<"$row")"; arch="$(jq -r '.archetype' <<<"$row")"
    file="$(jq -r '.file' <<<"$row")"; content="$(jq -r '.content' <<<"$row")"
    named="$(printf '%s\n' "$content" | awk 'NR==1 && $0!="---" {exit} NR>1 && $0=="---" {exit} NR>1 {print}' | yq -o=json -I=0 '.signals // []' | jq -r '.[]' 2>/dev/null || true)"
    [ -n "$named" ] || continue
    if [ "$layer" = "moot-archetype" ]; then declared=""; else
      declared="$(yq -N -o=json -I=0 "select(.kind == \"CrewArchetype\" and .metadata.name == \"$arch\") | [.spec.signals[].name]" <<<"$rendered" | sed '/^$/d' | jq -r '.[]' 2>/dev/null || true)"
    fi
    while IFS= read -r sig; do
      grep -qxF -- "$sig" <<<"$declared" || echo "$layer $arch $file names the undeclared signal $sig"
    done <<<"$named"
  done < <(yq -N -o=json -I=0 'select(.kind == "PromptModule" and (.metadata.labels["kubemoot.ai/layer"] == "moot-archetype" or .metadata.labels["kubemoot.ai/layer"] == "crew-archetype")) | {"layer": .metadata.labels["kubemoot.ai/layer"], "archetype": .metadata.labels["kubemoot.ai/archetype"], "file": .spec.file, "content": .spec.content}' <<<"$rendered")
}
[ -z "$(check_signals "$out")" ] || fail "an archetype file names a signal its archetype does not declare: $(check_signals "$out")"

# the frontmatter split reads only the fence at the top: a --- rule in the body is body, and CRLF line ends work
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
cp -r "$chart" "$work/chart"
mkdir -p "$work/chart/archetypes/crew/choir/roles/lead"
printf -- '---\r\ndescription: a choir\r\nsignals:\r\n  - name: harmony\r\n    meaning: the voices agree\r\n---\r\nFirst part.\r\n\r\n---\r\n\r\nAfter a horizontal rule.\r\n' > "$work/chart/archetypes/crew/choir/ARCHETYPE.md"
printf -- '---\nsignals: [harmony]\n---\nsing\n' > "$work/chart/archetypes/crew/choir/sing.md"
printf -- '---\nsignals: [harmony]\n---\nlead\n' > "$work/chart/archetypes/crew/choir/roles/lead/lead.md"
out_choir="$(helm template kubemoot-operator "$work/chart" --namespace kubemoot)"
[ "$(yq -N -o=json -I=0 'select(.kind == "CrewArchetype" and .metadata.name == "choir") | .spec.description' <<<"$out_choir")" = '"a choir"' ] \
  || fail "a CRLF ARCHETYPE.md must read its frontmatter"
overview="$(yq -N -o=json -I=0 'select(.kind == "PromptModule" and .spec.file == "crew-archetype-choir.md") | .spec.content' <<<"$out_choir")"
case "$overview" in *'First part.'*'---'*'After a horizontal rule.'*) ;; *) fail "a --- rule in the overview body must stay in the body: $overview";; esac
[ -z "$(check_signals "$out_choir")" ] || fail "a declared signal was flagged: $(check_signals "$out_choir")"

# negative cases: the check must fail on an undeclared signal, in a crew archetype and in a moot archetype
printf -- '---\nsignals: [harmony, discord]\n---\nsing\n' > "$work/chart/archetypes/crew/choir/sing.md"
out_bad="$(helm template kubemoot-operator "$work/chart" --namespace kubemoot)"
case "$(check_signals "$out_bad")" in *"crew-archetype choir sing.md names the undeclared signal discord"*) ;; *) fail "an undeclared signal in a crew archetype file must be caught";; esac
mkdir -p "$work/chart/archetypes/moot/town"
printf -- '---\ndescription: a town\n---\nbody\n' > "$work/chart/archetypes/moot/town/ARCHETYPE.md"
printf -- '---\nsignals: [harmony]\n---\nask\n' > "$work/chart/archetypes/moot/town/asking.md"
out_bad="$(helm template kubemoot-operator "$work/chart" --namespace kubemoot)"
case "$(check_signals "$out_bad")" in *"moot-archetype town asking.md names the undeclared signal harmony"*) ;; *) fail "a signal in a moot archetype file must be caught: a MootArchetype declares none";; esac
# a file with no frontmatter fence at the top is refused at render time
printf 'no fence\n' > "$work/chart/archetypes/crew/choir/ARCHETYPE.md"
if helm template kubemoot-operator "$work/chart" --namespace kubemoot >/dev/null 2>&1; then fail "an ARCHETYPE.md with no frontmatter must not render"; fi

echo "PASS: commons and panel render from their markdown directories; panel ships ratification off, its signals, roles, one recheck round and the generalists-first review; the defaults reach the operator; the CRDs are in crds/; the webhook skips internal objects by matchConditions"
