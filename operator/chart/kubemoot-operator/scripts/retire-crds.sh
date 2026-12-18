set -u
failed=0
for crd in $RETIRED_CRDS; do
  if ! group="$(kubectl get crd "$crd" -o jsonpath='{.spec.group}' 2>&1)"; then
    case "$group" in
      *NotFound*|*"not found"*) echo "$crd: already gone"; continue ;;
    esac
    echo "ERROR $crd: cannot read it: $group" >&2; failed=1; continue
  fi
  if [ "$group" != "kubemoot.ai" ]; then
    echo "$crd: group is '$group', not kubemoot.ai, skipped"; continue
  fi
  # A list that fails is never read as "no objects".
  if ! objects="$(kubectl get "$crd" --all-namespaces -o name 2>&1)"; then
    echo "ERROR $crd: its objects cannot be listed, so it is kept: $objects" >&2; failed=1; continue
  fi
  count="$(printf '%s' "$objects" | grep -c . || true)"
  if [ "$count" != 0 ]; then
    echo "$crd: $count object(s) remain, so the retired CRD is kept; delete them, then 'kubectl delete crd $crd'"
    continue
  fi
  if kubectl delete crd "$crd" --ignore-not-found; then
    echo "$crd: retired and deleted"
  else
    echo "ERROR $crd: the delete failed" >&2; failed=1
  fi
done
exit "$failed"
