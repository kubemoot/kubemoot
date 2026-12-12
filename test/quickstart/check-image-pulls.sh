#!/usr/bin/env bash
# Fail fast, with the pod and image named, when any pod in the cluster cannot pull an image.
# A component whose image is not loaded into kind (and has no public package) sits in
# ImagePullBackOff while the install reports success, and shows only later as a hang (a crew
# finalizer waiting on a store that never ran). Run it right after `kmctl install`.
#
# It reads state, not time: a container waiting on a pull failure is reported at once. A pod
# still pulling (ContainerCreating) is not a failure.
#
# Requires: kubectl (pointed at the cluster).
# Exit: 0 no pull failure, 1 at least one, 2 kubectl is missing.
# Sourced (by the tests), it defines the functions only.
set -euo pipefail

PULL_FAILURES="ImagePullBackOff ErrImagePull InvalidImageName ErrImageNeverPull"

# waiting_containers: one line per waiting container (init containers too), as
# "NAMESPACE/POD CONTAINER REASON IMAGE".
waiting_containers() {
  # shellcheck disable=SC2016 # a Go template, not shell expansions
  kubectl get pods -A -o go-template='{{range .items}}{{$pod := printf "%s/%s" .metadata.namespace .metadata.name}}{{range .status.initContainerStatuses}}{{if .state.waiting}}{{$pod}} {{.name}} {{.state.waiting.reason}} {{.image}}{{"\n"}}{{end}}{{end}}{{range .status.containerStatuses}}{{if .state.waiting}}{{$pod}} {{.name}} {{.state.waiting.reason}} {{.image}}{{"\n"}}{{end}}{{end}}{{end}}'
}

# pull_failures: the lines on stdin whose reason is a pull failure.
pull_failures() {
  local pod container reason image
  while read -r pod container reason image; do
    case " $PULL_FAILURES " in
      *" $reason "*) printf '%s %s %s %s\n' "$pod" "$container" "$reason" "$image" ;;
    esac
  done
}

main() {
  command -v kubectl >/dev/null 2>&1 || { echo "check-image-pulls: missing tool: kubectl" >&2; exit 2; }
  local failures
  failures="$(waiting_containers | pull_failures)"
  if [ -n "$failures" ]; then
    echo "check-image-pulls: a pod cannot pull its image (the candidate's image is not loaded into kind, or its package is not public):" >&2
    printf '  %s\n' "$failures" >&2
    return 1
  fi
  echo "check-image-pulls: no pod is stuck pulling an image"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
