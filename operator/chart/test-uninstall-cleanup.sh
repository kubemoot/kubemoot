#!/usr/bin/env bash
# Render tests for the uninstall cleanup hook (uninstallCleanup): a pre-delete Job that deletes every
# kubemoot.ai object while the operator still runs, with its own ServiceAccount, ClusterRole and binding as
# hook resources ordered before the Job, a least-privilege role (no Secrets), a hardened pod, an image the
# release stamps, and a switch that turns it all off. Needs helm and yq.
# Run from anywhere: operator/chart/test-uninstall-cleanup.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
render() { helm template kubemoot-operator "$chart" --namespace "${NS:-kubemoot}" "$@"; }
# hook <rendered> <kind>: the pre-delete hook document of a kind.
hook() { yq -N "select(.kind == \"$2\" and .metadata.annotations.\"helm.sh/hook\" == \"pre-delete\")" <<<"$1"; }

out="$(render)"
for kind in ServiceAccount ClusterRole ClusterRoleBinding Job; do
  [ "$(hook "$out" "$kind" | yq -N '.kind' | grep -c .)" = 1 ] || fail "want exactly one pre-delete $kind"
done

# The hook runs only on uninstall: the annotation is exactly pre-delete, never also an install or upgrade phase.
for kind in ServiceAccount ClusterRole ClusterRoleBinding Job; do
  [ "$(hook "$out" "$kind" | yq -N '.metadata.annotations."helm.sh/hook"')" = pre-delete ] \
    || fail "the $kind is not run only as pre-delete"
done
# Helm's default uninstall timeout is 300 s: the Job's deadline sits below it with the default timeoutSeconds.
[ "$(hook "$out" Job | yq -N '.spec.activeDeadlineSeconds')" -lt 300 ] || fail "the Job's deadline is not below helm's default 5m"

# Hook ordering: the access objects come before the Job, and all are removed after it, one policy for all.
weight() { hook "$out" "$1" | yq -N '.metadata.annotations."helm.sh/hook-weight"'; }
[ "$(weight ServiceAccount)" -lt "$(weight Job)" ] || fail "the ServiceAccount does not come before the Job"
[ "$(weight ClusterRole)" -lt "$(weight Job)" ] || fail "the ClusterRole does not come before the Job"
[ "$(weight ClusterRoleBinding)" -lt "$(weight Job)" ] || fail "the ClusterRoleBinding does not come before the Job"
[ "$(weight ClusterRole)" -lt "$(weight ClusterRoleBinding)" ] || fail "the binding does not come after the role"
for kind in ServiceAccount ClusterRole ClusterRoleBinding Job; do
  [ "$(hook "$out" "$kind" | yq -N '.metadata.annotations."helm.sh/hook-delete-policy"')" = before-hook-creation,hook-succeeded ] \
    || fail "the $kind has the wrong hook-delete-policy"
done

# Least privilege: get, list and delete on kubemoot.ai, nothing else, never a Secret.
role="$(hook "$out" ClusterRole)"
[ "$(yq -N '.rules | length' <<<"$role")" = 1 ] || fail "the ClusterRole holds more than one rule"
[ "$(yq -N '.rules[0].apiGroups | join(",")' <<<"$role")" = kubemoot.ai ] || fail "the rule is not limited to kubemoot.ai"
[ "$(yq -N '.rules[0].verbs | sort | join(",")' <<<"$role")" = delete,get,list ] || fail "the verbs are not get, list, delete"
grep -qi secret <<<"$role" && fail "the ClusterRole names Secrets"
true
# The binding joins the role to the hook's own ServiceAccount, which the Job runs as.
sa="$(hook "$out" ServiceAccount | yq -N '.metadata.name')"
crb="$(hook "$out" ClusterRoleBinding)"
[ "$(yq -N '.roleRef.name' <<<"$crb")" = "$(yq -N '.metadata.name' <<<"$role")" ] || fail "the binding names another role"
[ "$(yq -N '.subjects[0].name' <<<"$crb")" = "$sa" ] || fail "the binding names another ServiceAccount"
[ "$(yq -N '.subjects[0].namespace' <<<"$crb")" = kubemoot ] || fail "the binding names another namespace"
job="$(hook "$out" Job)"
[ "$(yq -N '.spec.template.spec.serviceAccountName' <<<"$job")" = "$sa" ] || fail "the Job does not run as the hook's ServiceAccount"
# The ClusterRole name carries the namespace so two releases never share one.
[ "$(NS=other render | yq -N 'select(.kind == "ClusterRole" and .metadata.annotations."helm.sh/hook" == "pre-delete") | .metadata.name')" \
  != "$(yq -N '.metadata.name' <<<"$role")" ] || fail "the ClusterRole name does not follow the namespace"

# The pod: non-root, read-only root, no capabilities, RuntimeDefault seccomp, no retries, a deadline.
pod='.spec.template.spec'
[ "$(yq -N "$pod.securityContext.runAsNonRoot" <<<"$job")" = true ] || fail "the pod may run as root"
[ "$(yq -N "$pod.securityContext.seccompProfile.type" <<<"$job")" = RuntimeDefault ] || fail "seccomp is not RuntimeDefault"
c="$pod.containers[0].securityContext"
[ "$(yq -N "$c.readOnlyRootFilesystem" <<<"$job")" = true ] || fail "the root filesystem is writable"
[ "$(yq -N "$c.allowPrivilegeEscalation" <<<"$job")" = false ] || fail "privilege escalation is allowed"
[ "$(yq -N "$c.capabilities.drop | join(\",\")" <<<"$job")" = ALL ] || fail "capabilities are not all dropped"
[ "$(yq -N '.spec.backoffLimit' <<<"$job")" = 0 ] || fail "the Job retries"
[ "$(yq -N '.spec.activeDeadlineSeconds' <<<"$job")" -gt "$(yq -N "$pod.containers[0].env[] | select(.name == \"DEADLINE_SECONDS\") | .value" <<<"$job")" ] \
  || fail "the Job's deadline does not sit behind the script's own"

[ "$(yq -N "$pod.containers[0].command" <<<"$job")" = null ] || fail "the Job sets a command; the image entrypoint must start bash"
# The script discovers the kinds from the API, never from a list, and ends on state.
script="$(yq -N "$pod.containers[0].args[1]" <<<"$job")"
grep -q 'api-resources --api-group="\$group"' <<<"$script" || fail "the script does not discover the kinds from the API"
grep -q 'group=kubemoot.ai' <<<"$script" || fail "the script does not name the kubemoot.ai group"
grep -q 'while \[ -n "\$left" \]' <<<"$script" || fail "the script does not wait until nothing is left"
grep -q 'finalizers' <<<"$script" || fail "the failure message does not say how to clear finalizers"
grep -qE 'kubectl (delete|get) (embeddingmodels|crews|moots)' <<<"$script" && fail "the script names a kind"
true

# The image is the stamped test-runner, resolved under the registry like every Kubemoot image.
[ "$(yq -N "$pod.containers[0].image" <<<"$job")" = ghcr.io/kubemoot/test-runner:0.0.0 ] || fail "the Job's image is not the test-runner"
[ "$(render --set global.imageRegistry=reg.example/k --set uninstallCleanup.image=test-runner:1.2.3 \
  | yq -N 'select(.kind == "Job" and .metadata.annotations."helm.sh/hook" == "pre-delete") | .spec.template.spec.containers[0].image')" \
  = reg.example/k/test-runner:1.2.3 ] || fail "the image does not follow the registry and the value"

# The timeout is a value; the switch removes every hook object and nothing else changes.
[ "$(render --set uninstallCleanup.timeoutSeconds=100 | yq -N 'select(.kind == "Job" and .metadata.annotations."helm.sh/hook" == "pre-delete") | .spec.activeDeadlineSeconds')" = 130 ] \
  || fail "timeoutSeconds does not set the deadlines"
off="$(render --set uninstallCleanup.enabled=false)"
[ "$(yq -N 'select(.metadata.annotations."helm.sh/hook" == "pre-delete") | .kind' <<<"$off" | grep -c .)" = 0 ] || fail "the switch leaves hook objects"
[ "$(yq -N '.kind' <<<"$off" | grep -c .)" = "$(( $(yq -N '.kind' <<<"$out" | grep -c .) - 4 ))" ] || fail "the switch changes more than the four hook objects"

# The script's behavior with a stubbed kubectl: a failed get is never "nothing left", a clean one ends at once.
script_file="$(mktemp)"
stubs="$(mktemp -d)"
trap 'rm -rf "$script_file" "$stubs"' EXIT
yq -N "$pod.containers[0].args[1]" <<<"$job" >"$script_file"
cat >"$stubs/kubectl" <<'STUB'
#!/usr/bin/env bash
# api-resources: one namespaced kind; get: per STUB_GET; delete: succeeds.
case "$1" in
  api-resources) [[ " $* " == *" --namespaced=true "* ]] && echo embeddingmodels.kubemoot.ai; exit 0 ;;
  delete) exit 0 ;;
  get)
    case "$STUB_GET" in
      forbidden) echo 'Error from server (Forbidden): embeddingmodels.kubemoot.ai is forbidden' >&2; exit 1 ;;
      left) echo 'EmbeddingModel   default   ours   [kubemoot.ai/embeddingmodel-finalizer]'; exit 0 ;;
      none) echo 'No resources found' >&2; exit 0 ;;
    esac ;;
esac
STUB
chmod +x "$stubs/kubectl"
run_script() { # run_script <STUB_GET> -> output, status in $rc
  set +e
  output="$(STUB_GET="$1" PATH="$stubs:$PATH" DEADLINE_SECONDS=2 RELEASE_NAMESPACE=kubemoot TMPDIR="$stubs" bash "$script_file" 2>&1)"
  rc=$?
  set -e
}
run_script none
[ "$rc" = 0 ] || fail "a clean get ('No resources found') does not end the script: $output"
run_script forbidden
[ "$rc" = 1 ] || fail "a forbidden get was read as nothing left (rc=$rc): $output"
grep -q 'UNREADABLE embeddingmodels.kubemoot.ai' <<<"$output" || fail "the failed get is not named: $output"
grep -q 'API could not be read' <<<"$output" || fail "the deadline message does not say the API could not be read: $output"
run_script left
[ "$rc" = 1 ] || fail "objects that stay do not fail the script (rc=$rc)"
grep -q 'embeddingmodel-finalizer' <<<"$output" && ! grep -q 'API could not be read' <<<"$output" || fail "a readable leftover is reported wrongly: $output"
echo "ok: uninstall cleanup renders as designed"
