#!/usr/bin/env bash
# Tests for reconcile-candidates.sh against a scratch repository (a component per release workflow,
# candidate tags, a chart candidate tag with its manifest) and a fake gh that serves canned runs per
# workflow and records the dispatches.
# Usage: bash .github/scripts/test-reconcile-candidates.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
script="${here}/reconcile-candidates.sh"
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
RELEASE_CHART="release-chart.yaml"
RELEASE_INDEXER="release-indexer.yaml"
FORCE_ARG="-f force_release=true"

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
# COMMIT is head, the default, older, or newer than the checked-out commit).
runs() {
  local spec status event commit sha out="[" file="$1"
  shift
  for spec in "$@"; do
    IFS=: read -r status event commit <<<"$spec"
    case "${commit:-head}" in
      head) sha=$(git -C "$repo" rev-parse HEAD) ;;
      older) sha=$(git -C "$repo" rev-parse HEAD~1) ;;
      newer) sha=$(g commit-tree -p HEAD -m newer "$(git -C "$repo" rev-parse 'HEAD^{tree}')") ;;
    esac
    out="${out}{\"status\":\"${status}\",\"event\":\"${event:-push}\",\"headSha\":\"${sha}\"},"
  done
  echo "${out%,}]" | sed 's/\[\]/[]/;s/,\]/]/' > "${work}/state/${file}.json"
}
dispatched() { cat "${work}/state/dispatched" 2>/dev/null || true; }

# A repository whose three components released a candidate and whose chart recorded them.
setup() {
  rm -rf "$repo" "${work:?}"/state/*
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
run() { (cd "$repo" && PATH="${work}/bin:${PATH}" GH_REPO=o/r RECONCILE_APPEAR_SECONDS=2 RECONCILE_APPEAR_POLL=1 bash "$script" >"${work}/out" 2>&1) && echo 0 || echo $?; }

# ---- the state is current ----
setup
check "every candidate current: nothing to do" 0 "$(run)"
check "and nothing is dispatched" "" "$(dispatched)"
check "and it says so" 1 "$(grep -c 'Every candidate is current with main' "${work}/out")"

# ---- a merge no push event announced (a bot merge) ----
setup; commit_file indexer/b.go b "chore(deps): bump"
check "a component whose sources moved past its candidate is a success" 0 "$(run)"
check "its release is dispatched with force_release, and the chart is left to follow it" "${RELEASE_INDEXER} ${FORCE_ARG}" "$(dispatched)"
check "the dispatch is a notice naming the component" 1 "$(grep -c '^::notice title=Candidates: indexer dispatched::' "${work}/out")"

setup; commit_file indexer/b.go b "chore(deps): bump"; commit_file operator/b.go b "chore(deps): bump"
check "two components behind both succeed" 0 "$(run)"
check "each release is dispatched once, the operator's from release.yaml" "release.yaml ${FORCE_ARG}
${RELEASE_INDEXER} ${FORCE_ARG}" "$(dispatched | sort -r)"

setup; commit_file indexer/README.md doc "docs: indexer"
check "a change outside the component's path filter leaves it current" 0 "$(run)"
check "and dispatches nothing" "" "$(dispatched)"

setup; commit_file indexer/b.go b "chore(deps): bump"; runs "${RELEASE_INDEXER}" in_progress
check "a release running for this commit is a wait" 0 "$(run)"
check "and dispatches nothing" "" "$(dispatched)"

setup; commit_file indexer/b.go b "chore(deps): bump"; runs "${RELEASE_INDEXER}" queued:push:newer
check "a queued release of a newer commit is a wait" 0 "$(run)"
check "and dispatches nothing" "" "$(dispatched)"

setup; commit_file indexer/b.go b "chore(deps): bump"; runs "${RELEASE_INDEXER}" in_progress:push:older completed
check "a running release of an older commit does not build this one: it is dispatched" 0 "$(run)"
check "and the dispatch is made" "${RELEASE_INDEXER} ${FORCE_ARG}" "$(dispatched)"

setup; commit_file indexer/b.go b "chore(deps): bump"; runs "${RELEASE_INDEXER}" completed completed
check "a finished push run that built nothing is dispatched, not waited for" 0 "$(run)"
check "and the dispatch is made" "${RELEASE_INDEXER} ${FORCE_ARG}" "$(dispatched)"

setup; commit_file indexer/b.go b "chore(deps): bump"; runs "${RELEASE_INDEXER}" completed:workflow_dispatch
check "a forced release that finished and left the state behind fails the job" 1 "$(run)"
check "and is not dispatched again" "" "$(dispatched)"
check "the error carries the recovery command" 1 "$(grep -c 'Recover: gh workflow run release-indexer.yaml --repo o/r --ref main -f force_release=true' "${work}/out")"

setup; commit_file indexer/b.go b "chore(deps): bump"; runs "${RELEASE_INDEXER}" completed:workflow_dispatch:older completed
check "a forced release of an older commit does not count: it is dispatched" 0 "$(run)"
check "and the dispatch is made" "${RELEASE_INDEXER} ${FORCE_ARG}" "$(dispatched)"

setup; commit_file indexer/b.go b "chore(deps): bump"; touch "${work}/state/refuse"
check "a refused dispatch fails the job" 1 "$(run)"
check "and names the recovery" 1 "$(grep -c 'Recover: gh workflow run release-indexer.yaml' "${work}/out")"

setup; commit_file indexer/b.go b "chore(deps): bump"; echo "HTTP 500" > "${work}/state/${RELEASE_INDEXER}.error"
check "runs that cannot be read fail the job" 1 "$(run)"
check "and dispatch nothing" "" "$(dispatched)"

setup; commit_file indexer/b.go b "chore(deps): bump"
check "a dry run succeeds" 0 "$(RECONCILE_DRY_RUN=true run)"
check "and dispatches nothing" "" "$(dispatched)"
check "but says the release would start" 1 "$(grep -c 'dry run' "${work}/out")"

# ---- the dispatch window: the next tick sees the run ----
setup; commit_file indexer/b.go b "chore(deps): bump"
check "the first tick dispatches" 0 "$(run)"
check "the second tick sees the dispatched run as active and dispatches nothing more" 0 "$(run)"
check "so the release was dispatched once" "${RELEASE_INDEXER} ${FORCE_ARG}" "$(dispatched)"
# The dispatched run fails: the forced state ends the loop.
sed -i 's/"queued"/"completed"/' "${work}/state/${RELEASE_INDEXER}.json"
check "a dispatched release that failed leaves the state behind: the next tick fails" 1 "$(run)"
check "and dispatches nothing again" "${RELEASE_INDEXER} ${FORCE_ARG}" "$(dispatched)"
check "every later tick fails the same way, so nothing loops" 1 "$(run)"
check "and still dispatches only once" "${RELEASE_INDEXER} ${FORCE_ARG}" "$(dispatched)"

setup; commit_file indexer/b.go b "chore(deps): bump"; touch "${work}/state/ghost"
check "a dispatched run that never appears is a success" 0 "$(run)"
check "with a warning that it was not listed" 1 "$(grep -c '^::warning title=Candidates: release-indexer.yaml not listed::' "${work}/out")"

# ---- a release sitting freezes the candidates ----
setup; commit_file indexer/b.go b "chore(deps): bump"
check "an open release sitting is a success" 0 "$(RELEASE_SITTING=2026-12-12T10:00Z run)"
check "and dispatches nothing" "" "$(dispatched)"
check "and says the sitting is active" 1 "$(grep -c '^::notice title=Candidates: skipped::release sitting active since 2026-12-12T10:00Z; reconcile skipped' "${work}/out")"
check "a release sitting with a dry run is the same" 0 "$(RELEASE_SITTING=x RECONCILE_DRY_RUN=true run)"
check "and dispatches nothing" "" "$(dispatched)"
check "an empty RELEASE_SITTING does not freeze" 0 "$(RELEASE_SITTING='' run)"
check "and the release is dispatched" "${RELEASE_INDEXER} ${FORCE_ARG}" "$(dispatched)"

# ---- a merge that makes no component image ----
setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix the install test"
check "a changed install test leaves the components current and the chart behind: a success" 0 "$(run)"
check "the chart release is dispatched, not forced" "${RELEASE_CHART}" "$(dispatched)"

setup; commit_file "${CHART_DIR}/templates.yaml" "t" "fix: chart"
check "a changed chart source is a chart candidate due" 0 "$(run)"
check "and the chart release is dispatched" "${RELEASE_CHART}" "$(dispatched)"

setup; commit_file docs/a.md doc "docs: a"
check "a change no candidate is built from dispatches nothing" "" "$(run >/dev/null; dispatched)"

setup; tag_candidate indexer 0.1.0-rc.2
check "a component candidate newer than the chart's pin is a chart candidate due" 0 "$(run)"
check "and the chart release is dispatched" "${RELEASE_CHART}" "$(dispatched)"

setup; g tag -d operator-chart-v0.1.0-rc.1 >/dev/null
check "no chart candidate at all is a chart candidate due" 0 "$(run)"
check "and the chart release is dispatched" "${RELEASE_CHART}" "$(dispatched)"

setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix"; runs "${RELEASE_CHART}" in_progress
check "a chart release running is a wait" 0 "$(run)"
check "and dispatches nothing" "" "$(dispatched)"

setup; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix"; runs "${RELEASE_CHART}" completed:workflow_dispatch
check "a chart release dispatched for this commit that left the chart behind fails the job" 1 "$(run)"
check "and is not dispatched again" "" "$(dispatched)"

setup; commit_file indexer/b.go b "chore(deps): bump"; commit_file "${TEST_DIR}/run.sh" "fixed" "test: fix"
check "a component behind and the chart behind: a success" 0 "$(run)"
check "only the component is dispatched: the chart follows its release" "${RELEASE_INDEXER} ${FORCE_ARG}" "$(dispatched)"

# ---- a stale rule is not a current one ----
setup; printf 'name: Release Indexer\non:\n  push:\n    paths-ignore:\n      - docs/**\n' > "${repo}/.github/workflows/${RELEASE_INDEXER}"; g add -A; g commit -q -m "ci: filter"
check "a filter the rule cannot read fails the job" 1 "$(run)"
check "and dispatches nothing" "" "$(dispatched)"

[ "$failures" -eq 0 ] || { echo "${failures} check(s) failed"; exit 1; }
echo "all checks passed"
