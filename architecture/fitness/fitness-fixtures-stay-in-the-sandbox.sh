#!/usr/bin/env bash
# Rule: fitness-fixtures-stay-in-the-sandbox
# ADL: NEVER [fitness-fixtures-stay-in-the-sandbox] a scenario's setup writes outside the trial's sandbox namespace: the allowlist of fixture kinds in operator/pkg/fitnessscript/setup.go holds no cluster-scoped kind and no kind that grants access (a Namespace, Node, Role, RoleBinding, ClusterRole, ClusterRoleBinding, Secret, ServiceAccount, CustomResourceDefinition, webhook configuration, PersistentVolume or StorageClass), fixtures are written only by applyFixture in fitness_setup_apply.go, which checks the kind against that allowlist and sets the namespace to the sandbox, the parser and the writer refuse a manifest with finalizers or owner references, no other fitness setup file writes an object but the sandbox namespace, its quota and network policy, the fixture identity (ServiceAccount, RoleBinding, token), the read binding and the CrewFitness status, the operator holds no kubebuilder RBAC on a fixture kind and applies fixtures only as the sandbox's fixture identity under the chart's kubemoot-fitness-fixtures ClusterRole (workload kinds only, never a Secret or access object), the read role a suite names is checked in code against the chart's one list (sandboxReadRoleAllowed in ensureReadBinding) and the operator's bind right names its roles in the chart, the wait file writes nothing, and a function that deletes a namespace checks isSandboxOf first, which needs the sandbox, trial and trial-namespace labels
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep and awk over the production Go sources of the fitness setup (no depguard: the rule is about which file writes which object, not about imports).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init fitness-fixtures-stay-in-the-sandbox "${1:-}"
ctl=operator/internal/controller
parser=operator/pkg/fitnessscript/setup.go
apply="${ctl}/fitness_setup_apply.go"
setup="${ctl}/fitness_setup.go"
waits="${ctl}/fitness_setup_wait.go"
# 1. The allowlist of fixture kinds (between the fixture-kinds markers) holds no cluster-scoped or access-granting kind.
if [ ! -f "${parser}" ]; then
  arch_fail "${parser} not found, so the fixture allowlist cannot be checked"
else
  kinds="$(awk '/fixture-kinds:begin/ {in_t=1; next} /fixture-kinds:end/ {in_t=0} in_t && /"[A-Za-z]+":/ {match($0, /"[A-Za-z]+"/); print substr($0, RSTART + 1, RLENGTH - 2)}' "${parser}")"
  if [ -z "${kinds}" ]; then
    arch_fail "${parser}: no fixture kinds found between the fixture-kinds markers, so the allowlist cannot be checked"
  fi
  while IFS= read -r kind; do
    case "${kind}" in
      Namespace|Node|PersistentVolume|StorageClass|ClusterRole|ClusterRoleBinding|Role|RoleBinding|Secret|ServiceAccount|CustomResourceDefinition|APIService|PriorityClass|IngressClass|MutatingWebhookConfiguration|ValidatingWebhookConfiguration)
        arch_fail "${parser}: ${kind} is in the fixture allowlist, and a fixture is never cluster-scoped or a grant of access" ;;
    esac
  done <<<"${kinds}"
fi
# 1b. The parser refuses a manifest with finalizers or owner references.
if [ -f "${parser}" ]; then
  grep -q 'Finalizers' "${parser}" || arch_fail "${parser}: the parser does not read metadata.finalizers, so a fixture could hold the sandbox's deletion"
  grep -q 'OwnerReferences' "${parser}" || arch_fail "${parser}: the parser does not read metadata.ownerReferences, so a fixture could be owned by an object elsewhere"
fi
# 2. The applier checks the allowlist and forces the sandbox namespace on every object it writes.
if [ ! -f "${apply}" ]; then
  arch_fail "${apply} not found, so the fixture writer cannot be checked"
else
  grep -q 'FixtureAPIVersion(' "${apply}" || arch_fail "${apply}: the fixture writer does not check the kind against the allowlist (FixtureAPIVersion)"
  grep -q 'obj\.SetNamespace(sandbox)' "${apply}" || arch_fail "${apply}: the fixture writer does not set the namespace of the object to the sandbox"
  grep -q 'GetFinalizers()' "${apply}" || arch_fail "${apply}: the fixture writer does not refuse finalizers"
  grep -q 'GetOwnerReferences()' "${apply}" || arch_fail "${apply}: the fixture writer does not refuse owner references"
  if grep -vE '^[[:space:]]*//' "${apply}" | grep -qE 'SetNamespace\((ns|namespace|obj\.GetNamespace\(\)|m\.|"[^"]*")'; then
    arch_fail "${apply}: the fixture writer sets a namespace other than the sandbox"
  fi
fi
# 3. The wait file writes nothing, and the setup file writes only the sandbox namespace, its quota, its network policy, the fixture identity
# (its ServiceAccount, RoleBinding and token) and the read binding, and the CrewFitness status.
writes='\.(Create|Update|Patch|Delete|DeleteAllOf)\('
if [ -f "${waits}" ]; then
  hit="$(grep -nE "${writes}" "${waits}" | grep -vE '^[0-9]+:[[:space:]]*//' || true)"
  [ -z "${hit}" ] || arch_fail "${waits}: the wait file writes an object: ${hit}"
fi
if [ -f "${setup}" ]; then
  while IFS= read -r line; do
    [ -z "${line}" ] && continue
    case "${line}" in
      *'(ctx, ns)'*|*'(ctx, ns,'*|*'(ctx, quota)'*|*'(ctx, cf)'*|*'(ctx, sandboxNetworkPolicy('*|*'(ctx, sa)'*|*'(ctx, binding)'*|*'(ctx, sa, req)'*) ;;
      *) arch_fail "${setup}: a write that is not the sandbox namespace, its quota, its network policy, the fixture identity, the read binding or the CrewFitness status: ${line}" ;;
    esac
  done < <(grep -nE "${writes}" "${setup}" | grep -vE '^[0-9]+:[[:space:]]*//' || true)
  # 4. A function that deletes a namespace checks isSandboxOf in the same function.
  unguarded="$(awk '
    /^func / { if (del && !guard) print name; name=$0; del=0; guard=0 }
    /\.Delete\(ctx, ns\)/ { del=1 }
    /isSandboxOf\(/ { guard=1 }
    END { if (del && !guard) print name }
  ' "${setup}")"
  while IFS= read -r fn; do
    [ -n "${fn}" ] && arch_fail "${setup}: deletes a namespace without checking isSandboxOf in the same function: ${fn}"
  done <<<"${unguarded}"
  guard="$(awk '/^func isSandboxOf/ {in_f=1} in_f {print} in_f && /^}/ {exit}' "${setup}")"
  for label in labelFitnessSandbox labelFitnessTrial labelFitnessTrialNamespace; do
    grep -q "${label}" <<<"${guard}" || arch_fail "${setup}: isSandboxOf does not check ${label}"
  done
else
  arch_fail "${setup} not found, so the sandbox delete cannot be checked"
fi
# 4b. The operator holds no write right on a fixture kind: a kubebuilder RBAC marker of the setup files names none, and fixtures are applied
# as the sandbox's fixture identity (a client the writer is given), never as the operator's own client.
fixture_resources='configmaps|pods|services|deployments|statefulsets|daemonsets|cronjobs|jobs|secrets'
for f in "${setup}" "${apply}" "${waits}"; do
  [ -f "${f}" ] || continue
  hit="$(grep -E '^// \+kubebuilder:rbac' "${f}" | grep -E "resources=([a-z/]+;)*(${fixture_resources})(;|,|$)" || true)"
  [ -z "${hit}" ] || arch_fail "${f}: the operator is given rights on a fixture kind, and fixtures are written under the fixtures ClusterRole instead: ${hit}"
done
if [ -f "${setup}" ] && grep -vE '^[[:space:]]*//' "${setup}" | grep -qE 'applyFixture\(ctx, r\b'; then
  arch_fail "${setup}: fixtures are applied with the operator's own client, not the fixture identity's"
fi
# 4c. The chart's fixtures ClusterRole holds only the verbs on the allowlisted workload kinds, and no Secret, access object or namespace.
role=operator/chart/kubemoot-operator/templates/fitness-fixtures-rbac.yaml
if [ ! -f "${role}" ]; then
  arch_fail "${role} not found, so the fixtures ClusterRole cannot be checked"
else
  rules="$(awk '/fitness-bind/ {exit} {print}' "${role}" | grep -E '^[[:space:]]*resources:' || true)"
  [ -n "${rules}" ] || arch_fail "${role}: no rules found in the fixtures ClusterRole"
  grep -qE '"(secrets|serviceaccounts|roles|rolebindings|clusterroles|clusterrolebindings|namespaces|nodes|persistentvolumes|\*)"' <<<"${rules}" &&
    arch_fail "${role}: the fixtures ClusterRole grants a Secret, an access object, a namespace or a wildcard: ${rules}"
fi
# 4d. The read role a suite names is checked against the chart's list before it is bound, and the chart's bind right names its roles.
if [ -f "${setup}" ]; then
  awk '/^func \(r \*CrewFitnessReconciler\) ensureReadBinding/ {in_f=1} in_f && /sandboxReadRoleAllowed\(/ {ok=1} in_f && /^}/ {exit} END {exit !ok}' "${setup}" ||
    arch_fail "${setup}: ensureReadBinding binds the suite's read role without checking it against the chart's list (sandboxReadRoleAllowed)"
fi
if [ -f "${role}" ]; then
  grep -A2 'verbs: \["bind"\]' "${role}" | grep -q 'resourceNames:' ||
    arch_fail "${role}: the operator's bind right does not name its roles (resourceNames), so it would bind any ClusterRole"
fi
# 5. No other fitness or controller code applies fixtures or writes through the fixture writer.
other="$(arch_scan 'applyFixture\(|SetupManifest\{' '' drop '*.go' | grep -vE "^\./(${ctl}/fitness_setup[a-z_]*\.go|operator/pkg/fitnessscript/)" || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "code outside the fitness setup files applies fixtures: ${line}"
done <<<"${other}"
arch_done
