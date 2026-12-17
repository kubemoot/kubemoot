#!/usr/bin/env bash
# The words the crew liaison says to a client's model are prompt files the chart ships and the pod mounts:
# a ConfigMap of prompts/liaison/*, mounted read-only at /etc/kubemoot/prompts, and a hash that rolls the
# pod when a file changes (a prompt file is read once).
set -euo pipefail
cd "$(dirname "$0")/kubemoot-operator"
fail() { echo "FAIL: $*" >&2; exit 1; }

out="$(helm template t . --namespace kubemoot-system --set liaison.enabled=true)"
cm="$(yq 'select(.kind == "ConfigMap" and .metadata.name == "t-kubemoot-operator-liaison-prompts")' <<<"$out")"
[ -n "$cm" ] || fail "no prompts ConfigMap for the liaison"
[ "$(yq '.data | keys | join(",")' <<<"$cm")" = "liaison-tools.md" ] || fail "the ConfigMap does not hold exactly liaison-tools.md"
file="$(yq '.data["liaison-tools.md"]' <<<"$cm")"
grep -q "section: hint-pending" <<<"$file" || fail "the file lost its sections"

deploy="$(yq 'select(.kind == "Deployment" and .metadata.name == "t-kubemoot-operator-liaison")' <<<"$out")"
[ "$(yq '.spec.template.spec.containers[0].volumeMounts[] | select(.name == "prompts") | .mountPath' <<<"$deploy")" = "/etc/kubemoot/prompts" ] \
  || fail "the prompts volume is not mounted at /etc/kubemoot/prompts"
[ "$(yq '.spec.template.spec.volumes[] | select(.name == "prompts") | .configMap.name' <<<"$deploy")" = "t-kubemoot-operator-liaison-prompts" ] \
  || fail "the prompts volume does not name the ConfigMap"
[ -n "$(yq '.spec.template.metadata.annotations["kubemoot.ai/prompts-hash"]' <<<"$deploy")" ] || fail "no prompts hash on the pod"

# The base prompt layer stays out of the liaison's files and the liaison's files out of the base layer.
modules="$(yq 'select(.kind == "PromptModule") | .spec.file' <<<"$out")"
grep -q "liaison-tools" <<<"$modules" && fail "liaison-tools.md became a PromptModule"
echo "ok: liaison prompt files render tests"
