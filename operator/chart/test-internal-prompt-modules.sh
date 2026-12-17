#!/usr/bin/env bash
# Every PromptModule the operator chart creates carries kubemoot.ai/internal=true. The PromptModule
# webhook skips those objects by a match condition on the new object; without the label a fresh install
# with the default failurePolicy Fail would wait on a webhook that is not running yet. An objectSelector
# is not enough: on UPDATE it also matches the old object, so an upgrade that first adds the label still
# calls a webhook path the previous operator does not serve (a 404, and the upgrade rolls back).
# Needs helm and yq. Run from anywhere: operator/chart/test-internal-prompt-modules.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
render() { helm template kubemoot-operator "$chart" --namespace kubemoot "$@"; }

check() {
  local out total labelled
  out="$(render "$@")"
  total="$(yq -N 'select(.kind == "PromptModule") | .metadata.name' <<<"$out" | grep -c . || true)"
  [ "${total}" -gt 0 ] || fail "no PromptModule rendered, so nothing was checked ($*)"
  labelled="$(yq -N 'select(.kind == "PromptModule" and .metadata.labels."kubemoot.ai/internal" == "true") | .metadata.name' <<<"$out" | grep -c . || true)"
  [ "${total}" = "${labelled}" ] || fail "${total} PromptModules rendered, ${labelled} carry kubemoot.ai/internal=true ($*): $(yq -N 'select(.kind == "PromptModule" and .metadata.labels."kubemoot.ai/internal" != "true") | .metadata.name' <<<"$out" | tr '\n' ' ')"
}

servers=(--set 'modelServers[0].name=gpu' --set 'modelServers[0].type=ollama'
  --set 'modelServers[0].endpoint=http://ollama.gpu:11434')
check
check "${servers[@]}"
check -f "$here/../../quickstart/operator-values.yaml"
webhook_check() {
  local out hook
  out="$(render --set webhook.enabled=true)"
  hook="$(yq -N 'select(.kind == "ValidatingWebhookConfiguration") | .webhooks[] | select(.name == "vpromptmodule.kubemoot.ai")' <<<"$out")"
  [ -n "$hook" ] || fail "the PromptModule webhook was not rendered, so its exclusion was not checked"
  [ "$(yq -N '.objectSelector' <<<"$hook")" = "null" ] \
    || fail "the PromptModule webhook uses an objectSelector, which matches the old object on UPDATE"
  yq -N '.matchConditions[].expression' <<<"$hook" | grep -q "kubemoot.ai/internal" \
    || fail "the PromptModule webhook has no match condition excluding kubemoot.ai/internal modules"
}
webhook_check
echo "PASS: every PromptModule the chart creates is internal, and the webhook skips them on upgrade"
