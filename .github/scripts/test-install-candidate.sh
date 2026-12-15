#!/usr/bin/env bash
# Tests for install-candidate.sh against a scratch repository (a component per release workflow, candidate
# tags, a chart candidate tag with its manifest) and a fake gh that serves canned runs per workflow. A hook
# script state/on-call-N runs in the repository when the fake gh is called the Nth time, so the state changes
# between two reads of the script (a release finishing, a candidate tagged) without a clock.
# Usage: bash .github/scripts/test-install-candidate.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
script="${here}/install-candidate.sh"
# shellcheck source=/dev/null
source "${here}/chart-sources.sh"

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
repo="${work}/repo"
RELEASE_INDEXER="release-indexer.yaml"

# Fake gh. `gh run list --workflow FILE --json status,event,headSha --jq EXPR` applies EXPR with jq to
# state/FILE.json (the runs, newest first), or fails with the text of state/FILE.error.
# `gh workflow run FILE ... ` appends "FILE ARGS" to state/dispatched, or fails when state/refuse exists.
cat > "${work}/bin/gh" <<EOF2
#!/usr/bin/env bash
if [ "\$1 \$2" = "workflow run" ]; then
  [ ! -f "${work}/state/refuse" ] || { echo "HTTP 403" >&2; exit 1; }
  case " \$* " in *" --ref main "*) ;; *) echo "fake gh: want --ref main" >&2; exit 2 ;; esac
  file="\$3"; shift 3
  args=""
  while [ \$# -gt 0 ]; do
    case "\$1" in -f) args="\${args} -f \$2"; shift ;; esac
    shift
  done
  echo "\${file}\${args}" >> "${work}/state/dispatched"
  if [ ! -f "${work}/state/ghost" ]; then
    [ -f "${work}/state/\${file}.json" ] || echo '[]' > "${work}/state/\${file}.json"
    jq --arg sha "\$(git rev-parse HEAD)" '[{status:"queued",event:"workflow_dispatch",headSha:\$sha}] + .' "${work}/state/\${file}.json" > "${work}/state/tmp.json"
    mv "${work}/state/tmp.json" "${work}/state/\${file}.json"
  fi
  exit 0
fi
calls=\$(( \$(cat "${work}/state/calls" 2>/dev/null || echo 0) + 1 )); echo "\$calls" > "${work}/state/calls"
if [ -f "${work}/state/on-call-\$calls" ]; then (cd "${repo}" && bash "${work}/state/on-call-\$calls"); fi
file="" expr=""
while [ \$# -gt 0 ]; do
  case "\$1" in
    --workflow) file="\$2"; shift ;;
    --jq) expr="\$2"; shift ;;
  esac
  shift
done
if [ -f "${work}/state/\${file}.error" ]; then cat "${work}/state/\${file}.error" >&2; exit 1; fi
[ -f "${work}/state/\${file}.json" ] || echo '[]' > "${work}/state/\${file}.json"
jq -r "\${expr}" "${work}/state/\${file}.json"
EOF2
chmod +x "${work}/bin/gh"

g() { git -C "$repo" -c user.name=t -c user.email=t@t "$@"; }
commit_file() { mkdir -p "$(dirname "${repo}/$1")"; echo "$2" > "${repo}/$1"; g add "$1"; g commit -q -m "$3"; }
# tag_candidate NAME VERSION: the candidate tag of a component on HEAD (the operator's has no prefix).
tag_candidate() {
  local tag="$1-v$2"
  [ "$1" != kubemoot-operator ] || tag="v$2"
  g tag "$tag" HEAD
}
PINS=$'kubemoot-operator 0.1.0-rc.1\ndashboard 0.1.0-rc.1\nindexer 0.1.0-rc.1'
# tag_chart PINS: a chart candidate on HEAD recording the sources of HEAD and PINS.
tag_chart() {
  local body
  body="$(cd "$repo" && chart_source_manifest HEAD)"$'\n'"$1"
  g tag -a "${2:-operator-chart-v0.1.0-rc.1}" -m "Operator chart candidate"$'\n\n'"$body" HEAD
}
# runs WORKFLOW [STATUS[:EVENT[:COMMIT]]...]: the runs of a workflow, newest first (EVENT defaults to push;
# COMMIT is head, the default, older, or newer than the checked-out commit; a fourth field is the hour of the
# run on 2026-01-01, default 00).
runs() {
  local spec status event commit when sha conclusion out="[" file="$1"
  shift
  for spec in "$@"; do
    IFS=: read -r status event commit when <<<"$spec"
    when="2026-01-01T${when:-00}:00:00Z"
    case "${commit:-head}" in
      head) sha=$(git -C "$repo" rev-parse HEAD) ;;
      older) sha=$(git -C "$repo" rev-parse HEAD~1) ;;
      newer) sha=$(g commit-tree -p HEAD -m newer "$(git -C "$repo" rev-parse 'HEAD^{tree}')") ;;
    esac
    conclusion=null
    [ "$status" != completed ] || conclusion="\"${CONCLUSION:-success}\""
    out="${out}{\"status\":\"${status}\",\"event\":\"${event:-push}\",\"headSha\":\"${sha}\",\"conclusion\":${conclusion},\"createdAt\":\"${when}\",\"updatedAt\":\"${when}\",\"url\":\"https://runs.test/${file}/${#out}\"},"
  done
  echo "${out%,}]" | sed 's/\[\]/[]/;s/,\]/]/' > "${work}/state/${file}.json"
}

# A repository whose three components released a candidate and whose chart recorded them.
setup() {
  rm -rf "$repo" "${work:?}"/state/* "${work}/github-output"
  git init -q "$repo"
  mkdir -p "${repo}/.github/workflows" "${repo}/${CHART_DIR}" "${repo}/${DASH_DIR}" "${repo}/${TEST_DIR}" "${repo}/indexer" "${repo}/operator" "${repo}/dashboard"
  printf 'name: Release\non:\n  push:\n    paths:\n      - '"'operator/**'"'\n      - '"'!operator/chart/**'"'\n' > "${repo}/.github/workflows/release.yaml"
  printf 'name: Release Dashboard\non:\n  push:\n    paths:\n      - '"'dashboard/**'"'\n' > "${repo}/.github/workflows/release-dashboard.yaml"
  printf 'name: Release Indexer\non:\n  push:\n    paths:\n      - '"'indexer/**'"'\n      - '"'!indexer/**.md'"'\n' > "${repo}/.github/workflows/${RELEASE_INDEXER}"
  printf 'indexer:\n  image: indexer:0.0.0\n' > "${repo}/${CHART_DIR}/values.yaml"
  echo chart > "${repo}/${DASH_DIR}/Chart.yaml"
  echo test > "${repo}/${TEST_DIR}/run.sh"
  echo a > "${repo}/indexer/a.go"; echo a > "${repo}/operator/a.go"; echo a > "${repo}/dashboard/a.ts"
  g add -A; g commit -q -m "feat: first"
  tag_candidate kubemoot-operator 0.1.0-rc.1; tag_candidate dashboard 0.1.0-rc.1; tag_candidate indexer 0.1.0-rc.1
  tag_chart "$PINS"
}
run() {
  (cd "$repo" && PATH="${work}/bin:${PATH}" GH_REPO=o/r INSTALL_CANDIDATE_POLL=0 INSTALL_CANDIDATE_FETCH="${FETCH:-true}" INSTALL_CANDIDATE_DEADLINE="${DEADLINE:-60}" \
    GITHUB_OUTPUT="${work}/github-output" bash "$script" >"${work}/out" 2>&1) && echo 0 || echo $?
}
output() { cat "${work}/github-output" 2>/dev/null || true; }
# hook N SCRIPT: SCRIPT runs in the repository when the fake gh is called the Nth time.
hook() { printf '%s
' "$2" > "${work}/state/on-call-$1"; }

# ---- the candidate is current ----
setup
check "every candidate current: ready" 0 "$(run)"
check "the candidate is the newest chart tag" "rc_tag=operator-chart-v0.1.0-rc.1" "$(output)"
check "and it says so" 1 "$(grep -c 'Installing the release candidate operator-chart-v0.1.0-rc.1' "${work}/out")"

setup; commit_file docs/a.md doc "docs: a"
check "a commit no candidate is built from leaves the candidate current" 0 "$(run)"

# ---- a component behind ----
setup; commit_file indexer/b.go b "fix: indexer"
check "a component behind with no release building it fails at once" 1 "$(run)"
check "naming the component and the command that builds it" 1 "$(grep -c 'indexer is behind this commit and no release-indexer.yaml run builds it: gh workflow run release-indexer.yaml --ref main -f force_release=true' "${work}/out")"
check "and no candidate is named" "" "$(output)"

setup; commit_file indexer/b.go b "fix: indexer"; runs release-indexer.yaml in_progress
check "a release running for it is waited for, to the safety-net deadline" 1 "$(DEADLINE=0 run)"
check "the deadline says what it waited for" 1 "$(grep -c 'still waiting at the deadline (indexer is behind this commit and release-indexer.yaml is queued or running)' "${work}/out")"

setup; commit_file indexer/b.go b "fix: indexer"; runs release-indexer.yaml queued:push:newer
check "a release of a newer commit counts as building it" 1 "$(DEADLINE=0 run)"
check "and is waited for" yes "$(grep -q 'is queued or running' "${work}/out" && echo yes)"

setup; commit_file indexer/b.go b "fix: indexer"; runs release-indexer.yaml completed:push
check "a finished release that built nothing is not waited for" 1 "$(run)"

# ---- the chain: component release, then chart release, then ready ----
# chart_message PINS: the message a chart candidate tag carries: the sources of HEAD and PINS.
chart_message() { printf 'Operator chart candidate\n\n%s\n%s\n' "$(cd "$repo" && chart_source_manifest HEAD)" "$1"; }
# hook_chart N TAG PINS: at the Nth gh call the chart candidate TAG appears on HEAD, recording PINS.
hook_chart() {
  chart_message "$3" > "${work}/state/chart-message-$1"
  hook "$1" "git -c user.name=t -c user.email=t@t tag -a $2 -F ${work}/state/chart-message-$1 HEAD"
}
NEW_PINS=$'kubemoot-operator 0.1.0-rc.1\ndashboard 0.1.0-rc.1\nindexer 0.1.0-rc.2'

setup; commit_file indexer/b.go b "fix: indexer"; runs release-indexer.yaml in_progress; runs release-chart.yaml queued
# Each read of the state makes one gh call, and a hook runs at the start of its call, after that read decided:
# read 1 sees the indexer release run; read 2 (the hook tags the indexer candidate during it) still sees it behind;
# read 3 finds the component current and the chart candidate behind with its release running; read 4 (the hook tags
# the chart candidate during it) still sees it behind; read 5 is ready.
hook 2 'git -c user.name=t -c user.email=t@t tag indexer-v0.1.0-rc.2 HEAD'
hook_chart 4 operator-chart-v0.1.0-rc.2 "$NEW_PINS"
check "waits for the component release, then for the chart release, then is ready" 0 "$(run)"
check "the candidate it ends on is the new chart candidate" "rc_tag=operator-chart-v0.1.0-rc.2" "$(output)"
check "it waited for four reads before it was ready" 4 "$(grep -c '^Waiting: ' "${work}/out")"

setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix the install test"
hook_chart 3 operator-chart-v0.1.0-rc.2 "$PINS"
check "one idle read (the chart release is about to start) is not a failure: the candidate appears and it is ready" 0 "$(run)"
check "on the candidate that appeared" "rc_tag=operator-chart-v0.1.0-rc.2" "$(output)"

# ---- the chart candidate behind ----
setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix the install test"; runs release-chart.yaml in_progress
check "a chart release running is waited for" 1 "$(DEADLINE=0 run)"
check "and the wait says so" 1 "$(grep -c 'still waiting at the deadline (the chart release is queued or running)' "${work}/out")"

setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix the install test"; CONCLUSION=failure runs release-chart.yaml completed
check "a chart release that failed for this commit fails the install at once" 1 "$(run)"
check "and names the run" 1 "$(grep -c 'the chart release finished (failure) for this commit or a newer one and the candidate is still behind: https://runs.test/release-chart.yaml/' "${work}/out")"

setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix the install test"; CONCLUSION=failure runs release-chart.yaml completed:push:older
check "a failure of an older commit's chart release does not count; nothing builds this one: it waits to the deadline" 1 "$(DEADLINE=0 run)"
check "no count of quiet reads decides: the wait names the missing run and the job that dispatches it" 1 "$(grep -c 'still waiting at the deadline (no release-chart.yaml run builds this commit yet (reconcile-candidates dispatches a missing release))' "${work}/out")"

setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix the install test"
runs release-chart.yaml completed:push:head completed:push:older
check "a finished chart run for this commit with the candidate still behind fails, however many reads came before" 1 "$(run)"
check "and names the run and its conclusion" 1 "$(grep -c 'the chart release finished (success) for this commit or a newer one and the candidate is still behind: https://runs.test/release-chart.yaml/' "${work}/out")"

# A component release that succeeded starts the chart release through workflow_run: until a chart run was created
# after its updatedAt, the start is still to come, and the wait goes on however many reads it takes.
setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix the install test"; runs release-indexer.yaml completed:push:head:05
check "a component release finished and no chart release yet: waits" 1 "$(DEADLINE=0 run)"
check "naming the release whose chart run is still to start" 1 "$(grep -m1 -c 'the component release https://runs.test/release-indexer.yaml/.* succeeded and has not started the chart release yet' "${work}/out")"

setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix the install test"; runs release-indexer.yaml completed:push:head:05; runs release-chart.yaml completed:workflow_run:older:03
check "a chart run created before the component release finished does not count as its start" 1 "$(DEADLINE=0 run)"
check "so the wait is still for the chart release to start" 1 "$(grep -m1 -c 'has not started the chart release yet' "${work}/out")"

setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix the install test"; runs release-indexer.yaml completed:push:head:05; CONCLUSION=failure runs release-chart.yaml completed:workflow_run:older:06
check "a failed chart run the component release started fails at once, even for an older commit" 1 "$(run)"
check "naming the run" 1 "$(grep -c 'the chart release the component release started failed: https://runs.test/release-chart.yaml/' "${work}/out")"

setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix the install test"; runs release-indexer.yaml completed:push:head:05; echo "HTTP 500" > "${work}/state/release-indexer.yaml.error"
check "an unreadable component run fails fast, not as a wait" 1 "$(run)"
check "naming the cause" 1 "$(grep -c 'could not read the component release runs' "${work}/out")"

setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix the install test"; runs release-indexer.yaml completed:push:head:05; runs release-chart.yaml completed:workflow_run:older:06
check "a chart run created after it that builds an older commit is not this commit's release: waits for the next" 1 "$(DEADLINE=0 run)"
check "without claiming the chart release has not started" 0 "$(grep -c 'has not started the chart release yet' "${work}/out")"

setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix the install test"; CONCLUSION=failure runs release-indexer.yaml completed:push:head:05
check "a component release that failed is not a start to wait for" 1 "$(DEADLINE=0 run)"
check "the wait names no chart start" 0 "$(grep -c 'has not started the chart release yet' "${work}/out")"

setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix the install test"; runs release-indexer.yaml completed:push:head:05
hook_chart 4 operator-chart-v0.1.0-rc.2 "$PINS"
check "the chart candidate appearing while it waits ends the wait with no failure" 0 "$(run)"

setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix the install test"
check "a tag refresh that fails fails the install" 1 "$(FETCH=false run)"
check "and says so" 1 "$(grep -c 'could not refresh the tags' "${work}/out")"

setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix the install test"; echo "HTTP 500" > "${work}/state/release-chart.yaml.error"
check "runs that cannot be read fail the install" 1 "$(run)"
check "naming the workflow" 1 "$(grep -c 'could not read the runs of release-chart.yaml' "${work}/out")"

setup; g tag -d operator-chart-v0.1.0-rc.1 >/dev/null
check "no chart candidate at all is behind, and with nothing building it waits to the deadline" 1 "$(DEADLINE=0 run)"

# ---- a stale rule is not a current one ----
setup; printf 'name: Release Indexer\non:\n  push:\n    paths-ignore:\n      - docs/**\n' > "${repo}/.github/workflows/${RELEASE_INDEXER}"; g add -A; g commit -q -m "ci: filter"
check "a filter the rule cannot read fails the install" 1 "$(run)"
check "and says the candidates cannot be compared" 1 "$(grep -c 'the candidates cannot be compared with this commit' "${work}/out")"

[ "$failures" -eq 0 ] || { echo "${failures} check(s) failed"; exit 1; }
echo "all checks passed"
