#!/usr/bin/env bash
# Fail fast, with the pod and image named, when any pod in the cluster cannot pull an image.
# A component whose image is not loaded into kind (and has no public package) sits in
# ImagePullBackOff while the install reports success, and shows only later as a hang (a crew
# finalizer waiting on a store that never ran). Run it right after `kubectl kmoot install`.
#
# It reads state, not time: a container waiting on a pull failure is reported at once. kubectl kmoot install
# ends when the crew is Ready, which does not wait for every pod, so a private package may still be
# ContainerCreating when it returns; the script waits until no container is creating or initializing
# (a pull failure then shows as ErrImagePull or ImagePullBackOff). PULL_WAIT_SECONDS (default 300) is
# a safety net only: when it passes with pods still creating, the script says so and passes, since
# a pod that is slow for another reason is not a pull failure.
#
# Requires: kubectl (pointed at the cluster).
# Exit: 0 no pull failure, 1 at least one, 2 kubectl is missing.
# Sourced (by the tests), it defines the functions only.
set -euo pipefail

PULL_FAILURES="ImagePullBackOff ErrImagePull InvalidImageName ErrImageNeverPull"
STILL_STARTING="ContainerCreating PodInitializing"
PULL_WAIT_SECONDS="${PULL_WAIT_SECONDS:-300}"

# pause: the interval between two looks at the pods.
pause() { sleep 3; }

# still_starting: the lines on stdin whose reason says the container has not started yet.
still_starting() {
  local pod container reason image
  while read -r pod container reason image; do
    case " $STILL_STARTING " in
      *" $reason "*) printf '%s %s %s %s\n' "$pod" "$container" "$reason" "$image" ;;
    esac
  done
}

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

# report_failures FAILURES: the message of a pull failure.
report_failures() {
  echo "check-image-pulls: a pod cannot pull its image (not loaded into kind, or its package is not public):" >&2
  printf '  %s\n' "$1" >&2
}

main() {
  command -v kubectl >/dev/null 2>&1 || { echo "check-image-pulls: missing tool: kubectl" >&2; exit 2; }
  local deadline waiting failures starting
  deadline=$(( $(date +%s) + PULL_WAIT_SECONDS ))
  while true; do
    waiting="$(waiting_containers)"
    failures="$(pull_failures <<<"$waiting")"
    if [ -n "$failures" ]; then report_failures "$failures"; return 1; fi
    starting="$(still_starting <<<"$waiting")"
    [ -n "$starting" ] || break
    if [ "$(date +%s)" -ge "$deadline" ]; then
      echo "check-image-pulls: still starting after ${PULL_WAIT_SECONDS}s, none is failing to pull (not a pull failure):" >&2
      printf '  %s\n' "$starting" >&2
      return 0
    fi
    pause
  done
  echo "check-image-pulls: no pod is stuck pulling an image"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
