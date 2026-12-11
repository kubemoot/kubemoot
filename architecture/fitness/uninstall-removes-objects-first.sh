#!/usr/bin/env bash
# Rule: uninstall-removes-objects-first
# ADL: ASSERT [uninstall-removes-objects-first] the operator chart's uninstall removes kubemoot.ai objects while the operator runs: the default render holds a Job run as a pre-delete hook that deletes every object of every kubemoot.ai kind and waits until none is left, with its own ServiceAccount, ClusterRole and binding, and nothing else in the chart's uninstall depends on it
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Cases: no-hook kinds-listed no-wait no-deadline broad-access hook-resources-linger runs-on-upgrade pod-not-hardened crd-not-granted
# Engine: helm template and yq, over the source rendered-chart (or the recorded rendered.yaml at the root of a tree, which is how
# the fixtures run offline). The chart is rendered in place, as scheduler-in-every-install does, so the two never disagree on its lock file.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init uninstall-removes-objects-first "${1:-}"
chart=operator/chart/kubemoot-operator

render="$(mktemp)"
trap 'rm -f "${render}"' EXIT
if [ -s rendered.yaml ]; then
  cp rendered.yaml "${render}"
elif [ -d "${chart}" ]; then
  helm dependency build "${chart}" >/dev/null 2>&1 || arch_fail "helm could not build the chart's dependencies"
  helm template check "${chart}" >"${render}" || arch_fail "helm could not render the chart with its defaults"
else
  arch_fail "neither ${chart} nor a rendered.yaml is here, so nothing can be checked"
fi

# hook <kind>: the documents of a kind run as a pre-delete hook (the annotation holds a list, so it is matched whole).
hook() { yq -N "select(.kind == \"$1\" and (.metadata.annotations.\"helm.sh/hook\" // \"\" | split(\",\") | contains([\"pre-delete\"])))" "${render}" 2>/dev/null; }

if [ "${FAILURES}" -eq 0 ]; then
  job="$(hook Job)"
  sa="$(hook ServiceAccount)"
  role="$(hook ClusterRole)"
  crb="$(hook ClusterRoleBinding)"
  if [ -z "${job}" ]; then
    arch_fail no-hook "the render holds no Job run as a pre-delete hook"
  else
    [ "$(yq -N '.metadata.annotations."helm.sh/hook"' <<<"${job}" | head -n 1)" = pre-delete ] ||
      arch_fail runs-on-upgrade "the hook's Job is annotated $(yq -N '.metadata.annotations."helm.sh/hook"' <<<"${job}" | head -n 1), not only pre-delete"
    script="$(yq -N '.spec.template.spec.containers[].args[]' <<<"${job}" 2>/dev/null; yq -N '.spec.template.spec.containers[].command[]' <<<"${job}" 2>/dev/null)"
    if ! { grep -qF 'kubectl api-resources' <<<"${script}" && grep -qF 'kubemoot.ai' <<<"${script}"; }; then
      arch_fail kinds-listed "the hook's script does not discover the kubemoot.ai kinds with kubectl api-resources"
    fi
    # A kind named in the script is a word after delete or get; a discovered kind reaches kubectl as a quoted variable.
    if grep -qE 'kubectl (delete|get) +[a-z]' <<<"${script}"; then
      arch_fail kinds-listed "the hook's script gives kubectl a kind by name instead of the kinds it discovered"
    fi
    if ! { grep -qE '^[[:space:]]*(while|until) ' <<<"${script}" && grep -qE 'kubectl get' <<<"${script}"; }; then
      arch_fail no-wait "the hook's script has no loop that reads what is left before it ends"
    fi
    [ -n "$(yq -N '.spec.activeDeadlineSeconds // ""' <<<"${job}" 2>/dev/null)" ] ||
      arch_fail no-deadline "the hook's Job has no activeDeadlineSeconds"
    ctx="$(yq -N '[.spec.template.spec.securityContext.runAsNonRoot, .spec.template.spec.securityContext.seccompProfile.type, (.spec.template.spec.containers | map(.securityContext.readOnlyRootFilesystem == true and .securityContext.allowPrivilegeEscalation == false and ((.securityContext.capabilities.drop // []) | contains(["ALL"])) and ((.securityContext.capabilities.add // []) | length == 0)) | all)] | join(",")' <<<"${job}" 2>/dev/null)"
    [ "${ctx}" = "true,RuntimeDefault,true" ] ||
      arch_fail pod-not-hardened "the hook's pod is not non-root, read-only, capability-free and RuntimeDefault (found ${ctx})"
  fi

  # The ServiceAccount, ClusterRole and binding are hook resources of their own, created before the Job.
  for kind in ServiceAccount ClusterRole ClusterRoleBinding; do
    doc="$(hook "${kind}")"
    if [ -z "${doc}" ]; then
      arch_fail hook-resources-linger "the render holds no ${kind} run as a pre-delete hook"
    elif [ "$(yq -N '.metadata.annotations."helm.sh/hook"' <<<"${doc}" | head -n 1)" != pre-delete ]; then
      arch_fail runs-on-upgrade "the hook's ${kind} is annotated $(yq -N '.metadata.annotations."helm.sh/hook"' <<<"${doc}" | head -n 1), not only pre-delete"
    elif ! yq -N '.metadata.annotations."helm.sh/hook-delete-policy" // ""' <<<"${doc}" | grep -qF before-hook-creation; then
      arch_fail hook-resources-linger "the hook's ${kind} has no before-hook-creation delete policy"
    fi
  done
  if [ -n "${role}" ]; then
    shape="$(yq -N '[.rules[] | (.apiGroups | sort | join(",")) + ":" + (.verbs | sort | join(","))] | join(";")' <<<"${role}" 2>/dev/null)"
    [ "${shape}" = "kubemoot.ai:delete,get,list" ] || arch_fail broad-access "the hook's ClusterRole grants ${shape}, not only get, list and delete on kubemoot.ai"
    yq -N '.rules[].resources[]' <<<"${role}" 2>/dev/null | grep -qi secret && arch_fail broad-access "the hook's ClusterRole names Secrets"
    # Every CRD the chart ships (the tree's own crds directory when it holds a recorded render) is listed by plural.
    crds="${chart}/crds"
    [ -s rendered.yaml ] && crds=crds
    if [ -d "${crds}" ]; then
      granted="$(yq -N '.rules[].resources[]' <<<"${role}" 2>/dev/null)"
      for crd in "${crds}"/*.yaml; do
        plural="$(yq -N '.spec.names.plural' "${crd}" 2>/dev/null)"
        grep -qxF "${plural}" <<<"${granted}" ||
          arch_fail crd-not-granted "the hook's ClusterRole does not list ${plural} (${crd}), a kubemoot.ai kind the chart ships"
      done
    fi
  fi
  [ -n "${sa}${crb}" ] || true
fi
arch_done
