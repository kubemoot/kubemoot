#!/usr/bin/env bash
# Tests for report-held-chart.sh against a fake gh that serves canned runs per workflow.
# Usage: bash .github/scripts/test-report-held-chart.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
script="${here}/report-held-chart.sh"

failures=0
check() {
  local name="$1" want="$2" got="$3"
  if [ "$want" = "$got" ]; then
    echo "ok   ${name}"
  else
    echo "FAIL ${name}: want [${want}] got [${got}]"
    failures=$((failures + 1))
  fi
}

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "${work}/bin" "${work}/state"

# Fake gh. `gh run list --workflow FILE --branch main --json status[,event|,headSha] --jq EXPR`
# applies EXPR with jq to state/FILE.json (the runs as gh returns them, newest first, an array of
# {"status": ..., "event": ..., "headSha": ...}), or fails with the text of state/FILE.error. A call without
# those arguments fails, and state/FILE.blank makes it print nothing and succeed.
# `gh workflow run FILE --ref main -f force_release=true` appends FILE to state/dispatched, or
# fails when state/dispatch.error exists.
cat > "${work}/bin/gh" <<EOF2
#!/usr/bin/env bash
if [ "\$1 \$2 \$3" = "workflow run release-chart.yaml" ]; then
  [ ! -f "${work}/state/chart.error" ] || { echo "HTTP 403" >&2; exit 1; }
  case " \$* " in *" --ref main "*) ;; *) echo "fake gh: want --ref main" >&2; exit 2 ;; esac
  echo "\$3" >> "${work}/state/chart_dispatched"
  exit 0
fi
if [ "\$1 \$2" = "workflow run" ]; then
  [ ! -f "${work}/state/dispatch.error" ] || { echo "HTTP 403" >&2; exit 1; }
  case " \$* " in *" --ref main -f force_release=true "*) ;; *) echo "fake gh: want --ref main -f force_release=true" >&2; exit 2 ;; esac
  echo "\$3" >> "${work}/state/dispatched"
  exit 0
fi
file="" expr="" branch="" json=""
while [ \$# -gt 0 ]; do
  case "\$1" in
    --workflow) file="\$2"; shift ;;
    --jq) expr="\$2"; shift ;;
    --branch) branch="\$2"; shift ;;
    --json) json="\$2"; shift ;;
  esac
  shift
done
case "\$json" in status|status,event|status,headSha) ;; *) json="" ;; esac
if [ -z "\$expr" ] || [ "\$branch" != main ] || [ -z "\$json" ]; then
  echo "fake gh: want --branch main --json status[,event|,headSha] --jq EXPR" >&2; exit 2
fi
if [ -f "${work}/state/\${file}.error" ]; then cat "${work}/state/\${file}.error" >&2; exit 1; fi
[ ! -f "${work}/state/\${file}.blank" ] || exit 0
jq -r "\${expr}" "${work}/state/\${file}.json"
EOF2
chmod +x "${work}/bin/gh"

reset() { rm -rf "${work:?}"/state/* "${work}/held.txt"; clear_tags; }
held_line() {
  echo "$1 0.1.0-rc.2: 3 commit(s) after abc123 touch its sources; build it: gh workflow run release-$1.yaml -f force_release=true" >> "${work}/held.txt"
}
# statuses COMPONENT [STATUS[:EVENT[:COMMIT]]...]: the runs of the component's release workflow,
# newest first (EVENT defaults to push; COMMIT is "head", the checked-out commit, the default,
# "older" or "newer" than it, or "unknown" to this checkout); no STATUS is a workflow that has
# never run.
statuses() {
  local spec status event commit sha out="["
  if [ $# -eq 1 ]; then echo '[]' > "${work}/state/release-$1.yaml.json"; return; fi
  for spec in "${@:2}"; do
    IFS=: read -r status event commit <<<"$spec"
    case "${commit:-head}" in
      head) sha=$(git -C "${work}/clone" rev-parse HEAD) ;;
      older) sha=$(git -C "${work}/clone" rev-parse HEAD~1) ;;
      newer) sha="$newer_sha" ;;
      unknown) sha="0123456789abcdef0123456789abcdef01234567" ;;
    esac
    out="${out}{\"status\":\"${status}\",\"event\":\"${event:-push}\",\"headSha\":\"${sha}\"},"
  done
  echo "${out%,}]" > "${work}/state/release-$1.yaml.json"
}

# The remote the script reads tags from: a bare repository and a clone of it, where the script
# runs. tag COMPONENT VERSION pushes COMPONENT-vVERSION to the remote (the operator's tag is
# vVERSION).
git init -q --bare "${work}/origin.git"
git init -q "${work}/clone"
git -C "${work}/clone" remote add origin "${work}/origin.git"
git -C "${work}/clone" -c user.name=t -c user.email=t@t commit -q --allow-empty -m older
git -C "${work}/clone" -c user.name=t -c user.email=t@t commit -q --allow-empty -m init
# A commit after HEAD that is not checked out: what a run for a newer push builds.
newer_sha=$(git -C "${work}/clone" -c user.name=t -c user.email=t@t commit-tree -p HEAD -m newer "$(git -C "${work}/clone" rev-parse 'HEAD^{tree}')")
tag() {
  local name="$1-v$2"
  [ "$1" != kubemoot-operator ] || name="v$2"
  git -C "${work}/clone" tag "$name" HEAD
  git -C "${work}/clone" push -q origin "refs/tags/${name}"
}
clear_tags() { git -C "${work}/clone" tag -l | xargs -r git -C "${work}/clone" tag -d >/dev/null; git -C "${work}/origin.git" tag -l | xargs -r git -C "${work}/origin.git" tag -d >/dev/null; }
run() { (cd "${work}/clone" && PATH="${work}/bin:${PATH}" GH_REPO=o/r bash "$script" "${work}/held.txt" >"${work}/out" 2>&1) && echo 0 || echo $?; }
dispatched() { cat "${work}/state/dispatched" 2>/dev/null || true; }
chart_dispatched() { cat "${work}/state/chart_dispatched" 2>/dev/null || true; }

reset
held_line dashboard; statuses dashboard in_progress completed
check "a component whose release is running is a wait" 0 "$(run)"
check "the wait is a notice naming the component" 1 "$(grep -c '^::notice title=Operator chart waits for dashboard::' "${work}/out")"

reset
held_line dashboard; statuses dashboard completed:workflow_dispatch completed
check "a component with no release running, after a forced release that did not clear the hold, fails the job" 1 "$(run)"
check "and dispatches nothing" "" "$(dispatched)"
check "the error names the component" 1 "$(grep -c '^::error title=Operator chart held: dashboard::' "${work}/out")"
check "the error carries the recovery command" 1 "$(grep -c 'Recover: gh workflow run release-dashboard.yaml -f force_release=true' "${work}/out")"

reset
held_line dashboard; statuses dashboard queued
check "a queued release is a wait" 0 "$(run)"

reset
held_line dashboard; statuses dashboard
check "a workflow with no runs at all is dispatched" 0 "$(run)"
check "the release is dispatched with force_release" "release-dashboard.yaml" "$(dispatched)"
check "the dispatch is a notice naming the component" 1 "$(grep -c '^::notice title=Operator chart dispatched dashboard::' "${work}/out")"

reset
held_line dashboard; statuses dashboard completed completed
check "a component whose last run built nothing is dispatched, not failed" 0 "$(run)"
check "and the dispatch names its workflow" "release-dashboard.yaml" "$(dispatched)"

reset
held_line dashboard; statuses dashboard completed:workflow_dispatch completed
tag dashboard 0.1.0-rc.2; tag dashboard 0.1.0-rc.10
check "a candidate tag newer than the held one means the plan was stale: a wait" 0 "$(run)"
check "the wait names the newer candidate (rc.10 sorts above rc.2)" 1 "$(grep -c '^::notice title=Operator chart waits for dashboard::dashboard 0.1.0-rc.10 was tagged after' "${work}/out")"
check "a stale plan dispatches nothing" "" "$(dispatched)"

reset
held_line dashboard; statuses dashboard completed:workflow_dispatch completed
tag dashboard 0.1.0-rc.2; tag dashboard 0.1.0-rc.1
check "the held version being the newest tag is not newer" 1 "$(run)"

reset
held_line kubemoot-operator; statuses kubemoot-operator completed:workflow_dispatch
tag kubemoot-operator 0.1.0-rc.3
check "the operator's candidate tag has no component prefix" 0 "$(run)"

reset
held_line dashboard; statuses dashboard completed completed; touch "${work}/state/dispatch.error"
check "a dispatch that is refused fails the job with the recovery command" 1 "$(run)"
check "and says so" 1 "$(grep -c 'Recover: gh workflow run release-dashboard.yaml -f force_release=true' "${work}/out")"

reset
held_line dashboard; statuses dashboard completed completed
rm -rf "${work}/origin.git"
check "tags that cannot be read from the remote fail the job" 1 "$(run)"
check "and the error says so" 1 "$(grep -c 'Could not read the tags of dashboard' "${work}/out")"
git init -q --bare "${work}/origin.git"

reset
held_line dashboard; held_line indexer
statuses dashboard in_progress; statuses indexer completed:workflow_dispatch
check "one stuck component among waiting ones fails the job" 1 "$(run)"
check "only the stuck component is an error" 1 "$(grep -c '^::error' "${work}/out")"
check "the waiting one is a notice" 1 "$(grep -c '^::notice' "${work}/out")"

# ---- the build is dispatched only when none is queued or running for this commit or a newer one ----
reset
held_line dashboard; statuses dashboard in_progress:push:older completed
check "a run of an older commit is not a wait: the release is dispatched" 0 "$(run)"
check "and the dispatch is made" "release-dashboard.yaml" "$(dispatched)"

reset
held_line dashboard; statuses dashboard queued:push:newer completed
check "a queued run of a newer commit is a wait" 0 "$(run)"
check "and dispatches nothing" "" "$(dispatched)"

reset
held_line dashboard; statuses dashboard in_progress:push:head completed
check "a running run of this commit is a wait" 0 "$(run)"
check "and dispatches nothing" "" "$(dispatched)"

reset
held_line dashboard; statuses dashboard queued:workflow_dispatch:head completed
check "a forced release already queued for this commit is not dispatched again" 0 "$(run)"
check "no duplicate dispatch" "" "$(dispatched)"

reset
held_line dashboard; statuses dashboard in_progress:push:unknown completed
check "a run of a commit this checkout does not know counts as newer: a wait" 0 "$(run)"
check "and dispatches nothing" "" "$(dispatched)"

# ---- the event flow: each finished release dispatches the chart, each chart run decides again ----
# The release's last job runs dispatch-chart.sh (its own cases, the refused dispatch and the gate on
# workflow_dispatch, are in test-dispatch-chart.sh); the chart run then reports what is still held. A
# run with another component still missing holds and dispatches nothing new; with nothing held the
# chart releases.
chart_dispatch() { (PATH="${work}/bin:${PATH}" GH_REPO=o/r bash "${here}/dispatch-chart.sh" >"${work}/out" 2>&1) && echo 0 || echo $?; }

reset
held_line dashboard; statuses dashboard completed
check "one component finishing: its last job dispatches the chart" 0 "$(chart_dispatch)"
check "exactly once" "release-chart.yaml" "$(chart_dispatched)"
: > "${work}/held.txt"
check "and the chart run, with nothing held, releases (nothing to report)" 0 "$(run)"
check "dispatching no build" "" "$(dispatched)"

for order in "dashboard indexer" "indexer dashboard"; do
  reset
  first="${order% *}"; second="${order#* }"
  statuses "$first" completed; statuses "$second" in_progress
  check "two components, ${first} finishing first: its last job dispatches the chart" 0 "$(chart_dispatch)"
  held_line "$second"
  check "the chart run holds: ${second} is still running" 0 "$(run)"
  check "and dispatches no build" "" "$(dispatched)"
  check "the hold is a wait naming ${second}" 1 "$(grep -c "^::notice title=Operator chart waits for ${second}::" "${work}/out")"
  statuses "$second" completed
  check "${second} finishing: its last job dispatches the chart" 0 "$(chart_dispatch)"
  : > "${work}/held.txt"
  check "the chart run now releases: nothing is held" 0 "$(run)"
  check "each finished release dispatched the chart once, two in all" "release-chart.yaml
release-chart.yaml" "$(chart_dispatched)"
done

reset
held_line indexer; statuses indexer completed:workflow_dispatch completed
check "a failed component: no release is running, so the job is red" 1 "$(run)"
check "naming the component and the recovery command" 1 "$(grep -c 'Recover: gh workflow run release-indexer.yaml -f force_release=true' "${work}/out")"
check "and dispatching neither a build nor a chart" "" "$(dispatched)$(chart_dispatched)"


reset
held_line dashboard; echo 'HTTP 502: bad gateway' > "${work}/state/release-dashboard.yaml.error"
check "unreadable runs fail the job" 1 "$(run)"
check "the error says the runs could not be read" 1 "$(grep -c 'Could not read the runs of release-dashboard.yaml' "${work}/out")"

reset
held_line dashboard; : > "${work}/state/release-dashboard.yaml.blank"
check "an answer that is not a count fails the job" 1 "$(run)"
check "and is reported as runs that could not be read" 1 "$(grep -c 'Could not read the runs of release-dashboard.yaml' "${work}/out")"

reset
echo "dashboard: cannot list the commits" > "${work}/held.txt"
check "a line that names no workflow fails the job" 1 "$(run)"

reset
: > "${work}/held.txt"
check "an empty file is nothing held" 0 "$(run)"

reset
held_line dashboard; statuses dashboard completed:workflow_dispatch
summary="${work}/summary.md"
(cd "${work}/clone" && PATH="${work}/bin:${PATH}" GH_REPO=o/r GITHUB_STEP_SUMMARY="$summary" bash "$script" "${work}/held.txt" >/dev/null 2>&1) || true
check "the report goes to the step summary as plain markdown" 1 "$(grep -c '^- \*\*Operator chart held: dashboard\*\*: No release-dashboard.yaml run' "$summary")"
check "the summary holds no workflow command" 0 "$(grep -c '^::' "$summary")"

check "a missing file is a usage error" 64 "$(cd "${work}/clone" && PATH="${work}/bin:${PATH}" GH_REPO=o/r bash "$script" "${work}/absent" >/dev/null 2>&1 && echo 0 || echo $?)"

# Runners without gh read the runs from the REST API with curl.
cat > "${work}/bin/curl" <<EOF2
url="\${@: -1}"
wf=\$(sed -n 's#.*/workflows/\\([^/]*\\)/runs.*#\\1#p' <<<"\$url")
[ -f "${work}/state/\${wf}.json" ] || exit 22
printf '{"total_count":1,"workflow_runs":['
jq -c '[.[] | {status: .status, head_commit: {message: "x"}}]' "${work}/state/\${wf}.json" | sed 's/^\\[//; s/\\]\$//'
printf ']}'
EOF2
chmod +x "${work}/bin/curl"
api_run() { (cd "${work}/clone" && PATH="${work}/bin:${PATH}" GH_REPO=o/r GH_TOKEN=t HELD_CHART_USE_API=1 bash "$script" "${work}/held.txt" >"${work}/out" 2>&1) && echo 0 || echo $?; }
reset; held_line dashboard; statuses dashboard in_progress completed
check "without gh, a running release read from the API is a wait" 0 "$(api_run)"
reset; held_line dashboard; statuses dashboard completed:workflow_dispatch completed
check "without gh, no running release read from the API fails the job" 1 "$(api_run)"
reset; held_line dashboard; statuses dashboard completed:workflow_dispatch
check "without gh, zero other runs is not running" 1 "$(api_run)"
reset; held_line nosuch
check "without gh, an unreadable API answer fails the job" 1 "$(api_run)"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
