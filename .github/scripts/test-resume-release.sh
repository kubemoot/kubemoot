#!/usr/bin/env bash
# Tests resume-release.sh against a fake curl that serves canned API answers from files.
# Usage: bash .github/scripts/test-resume-release.sh   (exit 0 = all passed)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
script="${here}/resume-release.sh"
failures=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi; }

work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
mkdir -p "${work}/bin" "${work}/api"
RUN=4242
TAG=operator-chart-v0.97.0
API=https://api.test

# Fake curl: the answer for https://api.test/<path> is the file api/<path with / as _>. A path
# with no file is a failure (curl -f) or, with -w, a 404. api/<name>.code overrides the code.
cat > "${work}/bin/curl" <<EOF2
#!/usr/bin/env bash
out="" url="" wcode=""
while [ \$# -gt 0 ]; do
  case "\$1" in
    -o) out="\$2"; shift ;;
    -w) wcode=1; shift ;;
    http*) url="\$1" ;;
  esac
  shift
done
name="\$(echo "\${url#${API}/}" | sed 's#[/?&=]#_#g')"
f="${work}/api/\${name}"
if [ -n "\$wcode" ]; then
  [ -z "\$out" ] || [ ! -f "\$f" ] || cp "\$f" "\$out"
  if [ -f "\${f}.code" ]; then cat "\${f}.code"; elif [ -f "\$f" ]; then printf 200; else printf 404; fi
  exit 0
fi
[ -f "\$f" ] || exit 22
if [ -n "\$out" ]; then cp "\$f" "\$out"; else cat "\$f"; fi
EOF2
chmod +x "${work}/bin/curl"

put() { printf '%s\n' "$2" > "${work}/api/$1"; }
good_run() {
  jq -nc --arg id "$RUN" '{path:".github/workflows/publish-release.yaml",created_at:"2026-12-10T10:00:00Z",event:"workflow_dispatch",head_branch:"main",status:"completed",repository:{full_name:"o/r"}}'
}
good_jobs='{"jobs":[{"name":"publish","conclusion":"success"},{"name":"attest (a)","conclusion":"success"},{"name":"attest (b)","conclusion":"success"},{"name":"quickstart / kind","conclusion":"success"},{"name":"quickstart-candidate / kind","conclusion":"failure"},{"name":"release","conclusion":"failure"}]}'
good_artifacts='{"artifacts":[{"name":"release-files","expired":false,"archive_download_url":"'"${API}"'/repos/o/r/actions/artifacts/11/zip"},{"name":"provenance-0","expired":false,"archive_download_url":"x"}]}'

mkzip() {
  rm -f "${work}/art.zip"
  (cd "${work}/zip" && zip -q ../art.zip releases.tsv)
  mv "${work}/art.zip" "${work}/api/repos_o_r_actions_artifacts_11_zip"
}
reset() {
  rm -rf "${work}/api" "${work}/zip"; mkdir -p "${work}/api" "${work}/zip"
  printf '%s\t%s\t%s\n' "$TAG" "Kubemoot 0.97.0" notes.md > "${work}/zip/releases.tsv"
  mkzip
  put "repos_o_r_actions_runs_${RUN}" "$(good_run)"
  put "repos_o_r_actions_runs_${RUN}_jobs_per_page_100_filter_latest" "$good_jobs"
  put "repos_o_r_actions_runs_${RUN}_artifacts_per_page_100" "$good_artifacts"
  put "repos_o_r_git_ref_tags_${TAG}" '{"ref":"refs/tags/x"}'
}
run() {
  rm -f "${work}/gh_output"
  PATH="${work}/bin:${PATH}" GH_TOKEN=t GH_REPO=o/r GITHUB_API_URL="$API" GITHUB_OUTPUT="${work}/gh_output" \
    bash "$script" "${1-$RUN}" "${2-}" >"${work}/out" 2>&1 && echo 0 || echo $?
}
mutate_run() { put "repos_o_r_actions_runs_${RUN}" "$(good_run | jq -c "$1")"; }
says() { grep -c -- "$1" "${work}/out" || true; }

reset
check "a published run with its tag and artifacts is resumable" 0 "$(run)"
check "it prints the chart version" 1 "$(says 'chart_version=0.97.0')"
check "and writes it to GITHUB_OUTPUT" "chart_version=0.97.0" "$(cat "${work}/gh_output")"

reset; mutate_run '.path = ".github/workflows/other.yaml"'
check "another workflow's run is refused" "1|1" "$(run)|$(says 'is not a Publish Release run')"
reset; mutate_run '.path = ".github/workflows/publish-release.yaml@refs/heads/main"'
check "a run path with its ref suffix is accepted" 0 "$(run)"
reset; mutate_run '.head_branch = "feature"'
check "a run on another branch is refused" "1|1" "$(run)|$(says 'did not run on main')"
reset; mutate_run '.event = "push"'
check "a run not started by a dispatch is refused" 1 "$(run)"
reset; mutate_run '.status = "in_progress"'
check "a running run is refused" "1|1" "$(run)|$(says 'has not finished')"
reset; mutate_run '.repository.full_name = "other/r"'
check "a run of another repository is refused" 1 "$(run)"
reset; rm "${work}/api/repos_o_r_actions_runs_${RUN}"
check "a run that does not exist is refused" "1|1" "$(run)|$(says 'does not exist')"
reset; echo 502 > "${work}/api/repos_o_r_actions_runs_${RUN}.code"
check "a run lookup that answers 502 fails closed" 2 "$(run)"

reset; put "repos_o_r_actions_runs_${RUN}_jobs_per_page_100_filter_latest" '{"jobs":[{"name":"publish","conclusion":"failure"}]}'
check "a failed publish is refused" "1|1" "$(run)|$(says 'publish job of run .* did not succeed')"
reset; put "repos_o_r_actions_runs_${RUN}_jobs_per_page_100_filter_latest" '{"jobs":[{"name":"publish","conclusion":"success"},{"name":"attest","conclusion":"skipped"}]}'
check "a dry run (attest skipped) is refused" "1|1" "$(run)|$(says 'attest jobs')"
reset; put "repos_o_r_actions_runs_${RUN}_jobs_per_page_100_filter_latest" '{"jobs":[{"name":"publish","conclusion":"success"},{"name":"attest (a)","conclusion":"success"},{"name":"attest (b)","conclusion":"failure"}]}'
check "one failed attest job is refused" 1 "$(run)"
reset; put "repos_o_r_actions_runs_${RUN}_jobs_per_page_100_filter_latest" '{"jobs":[{"name":"publish","conclusion":"success"}]}'
check "no attest job is refused" 1 "$(run)"
reset; put "repos_o_r_actions_runs_${RUN}_jobs_per_page_100_filter_latest" '{"jobs":[{"name":"publish","conclusion":"skipped"},{"name":"attest","conclusion":"skipped"}]}'
check "a resume run itself (publish skipped) is refused" 1 "$(run)"
reset; put "repos_o_r_actions_runs_${RUN}_jobs_per_page_100_filter_latest" '{"jobs":[{"name":"publish","conclusion":"success"},{"name":"attest","conclusion":"success"},{"name":"quickstart / kind","conclusion":"failure"}]}'
check "a failed quickstart is refused" "1|1" "$(run)|$(says 'quickstart of run .* did not succeed')"
reset; put "repos_o_r_actions_runs_${RUN}_jobs_per_page_100_filter_latest" '{"jobs":[{"name":"publish","conclusion":"success"},{"name":"attest","conclusion":"success"}]}'
check "a run with no quickstart job is refused" 1 "$(run)"
reset; put "repos_o_r_actions_runs_${RUN}_jobs_per_page_100_filter_latest" '{"jobs":[{"name":"publish","conclusion":"success"},{"name":"attest","conclusion":"success"},{"name":"quickstart / quickstart","conclusion":"success"},{"name":"quickstart / manifests","conclusion":"skipped"}]}'
check "a quickstart job the release skips (manifests) is not a verdict" 0 "$(run)"
reset; put "repos_o_r_actions_runs_${RUN}_jobs_per_page_100_filter_latest" '{"jobs":[{"name":"publish","conclusion":"success"},{"name":"attest","conclusion":"success"},{"name":"quickstart / quickstart","conclusion":"skipped"},{"name":"quickstart / manifests","conclusion":"skipped"}]}'
check "a quickstart that only skipped is refused" 1 "$(run)"
reset; rm "${work}/api/repos_o_r_actions_runs_${RUN}_jobs_per_page_100_filter_latest"
check "unreadable jobs fail closed" 2 "$(run)"

reset; put "repos_o_r_actions_runs_${RUN}_artifacts_per_page_100" '{"artifacts":[{"name":"release-files","expired":true,"archive_download_url":"x"},{"name":"provenance-0","expired":false}]}'
check "an expired release-files is refused" "1|1" "$(run)|$(says 'missing or expired')"
reset; put "repos_o_r_actions_runs_${RUN}_artifacts_per_page_100" '{"artifacts":[{"name":"release-files","expired":false,"archive_download_url":"x"},{"name":"provenance-0","expired":true}]}'
check "expired provenance is refused" "1|1" "$(run)|$(says 'provenance-\* artifacts')"
reset; put "repos_o_r_actions_runs_${RUN}_artifacts_per_page_100" '{"artifacts":[{"name":"release-files","expired":false,"archive_download_url":"x"}]}'
check "no provenance artifact is refused" 1 "$(run)"
reset; put "repos_o_r_actions_runs_${RUN}_artifacts_per_page_100" '{"artifacts":[]}'
check "no artifacts at all is refused and says 30 days" "1|1" "$(run)|$(says '30 days')"

reset; rm "${work}/api/repos_o_r_actions_artifacts_11_zip"
check "a release-files download that fails fails closed" 2 "$(run)"
reset; echo 'not a zip' > "${work}/api/repos_o_r_actions_artifacts_11_zip"
check "an artifact without releases.tsv is refused" 1 "$(run)"
reset; printf 'alpha-v1.0.0\tx\tn.md\n' > "${work}/zip/releases.tsv"
mkzip
check "a first release that is not the operator chart is refused" "1|1" "$(run)|$(says 'not an operator-chart-vX.Y.Z tag')"

reset; rm "${work}/api/repos_o_r_git_ref_tags_${TAG}"
check "a final tag that does not exist is refused" "1|1" "$(run)|$(says 'does not exist on the remote')"
reset; echo 500 > "${work}/api/repos_o_r_git_ref_tags_${TAG}.code"
check "a tag lookup that answers 500 fails closed" 2 "$(run)"

reset
check "a non-numeric run id is a usage error" 64 "$(run 'abc')"
check "an empty run id is a usage error" 64 "$(run '')"
check "a run id with a path in it is a usage error" 64 "$(run '12/../3')"
check "no token is a usage error" 64 "$(PATH="${work}/bin:${PATH}" GH_REPO=o/r GH_TOKEN='' bash "$script" "$RUN" >/dev/null 2>&1 && echo 0 || echo $?)"
check "no repository is a usage error" 64 "$(PATH="${work}/bin:${PATH}" GH_REPO='' GITHUB_REPOSITORY='' GH_TOKEN=t bash "$script" "$RUN" >/dev/null 2>&1 && echo 0 || echo $?)"


# A failed quickstart is accepted only with quickstart_run: a Quickstart run on main, newer than the resumed
# run, that passed for the published chart version.
QR=5151
JOBS_KEY="repos_o_r_actions_runs_${RUN}_jobs_per_page_100_filter_latest"
QR_KEY="repos_o_r_actions_runs_${QR}"
QR_ARTIFACTS_KEY="${QR_KEY}_artifacts_per_page_100"
QR_ZIP_KEY="repos_o_r_actions_artifacts_21_zip"
failed_jobs='{"jobs":[{"name":"publish","conclusion":"success"},{"name":"attest","conclusion":"success"},{"name":"quickstart / kind","conclusion":"failure"}]}'
good_qrun() {
  jq -nc '{path:".github/workflows/quickstart.yaml",created_at:"2026-12-11T10:00:00Z",head_branch:"main",status:"completed",conclusion:"success",repository:{full_name:"o/r"}}'
}
mutate_qrun() { put "$QR_KEY" "$(good_qrun | jq -c "$1")"; }
verdict_zip() { # verdict_zip RESULT SUBJECT
  rm -rf "${work}/vz" "${work}/api/${QR_ZIP_KEY}"; mkdir -p "${work}/vz"
  printf '1\t%s\t%s\t\n' "$1" "$2" > "${work}/vz/verdict-1.tsv"
  (cd "${work}/vz" && zip -q ../v.zip verdict-1.tsv)
  mv "${work}/v.zip" "${work}/api/${QR_ZIP_KEY}"
}
reset_qr() {
  reset; put "$JOBS_KEY" "$failed_jobs"
  put "$QR_KEY" "$(good_qrun)"
  put "$QR_ARTIFACTS_KEY" '{"artifacts":[{"name":"quickstart-verdict-dispatch-copy-1","expired":false,"archive_download_url":"'"${API}"'/repos/o/r/actions/artifacts/21/zip"}]}'
  verdict_zip PASS "chart 0.97.0"
}
refused_for() { check "$1" "1|1" "$(run "$RUN" "$QR")|$(says "$2")"; }

reset_qr
check "a failed quickstart with no quickstart_run is refused and names the way out" "1|1" "$(run)|$(says 'pass quickstart_run')"
check "a failed quickstart with a passing Quickstart run of the version is accepted" 0 "$(run "$RUN" "$QR")"
check "the accepted run prints the chart version" 1 "$(says 'chart_version=0.97.0')"
reset; put "$JOBS_KEY" "$good_jobs"
check "a quickstart_run is ignored when the run's own quickstart succeeded" 0 "$(run "$RUN" "$QR")"
reset_qr; mutate_qrun '.path = ".github/workflows/other.yaml"'
refused_for "another workflow's run is refused" 'is not a Quickstart run'
reset_qr; mutate_qrun '.head_branch = "feature"'
refused_for "a Quickstart run not on main is refused" 'did not run on main'
reset_qr; mutate_qrun '.conclusion = "failure"'
refused_for "a failed Quickstart run is refused" 'did not succeed'
reset_qr; mutate_qrun '.created_at = "2026-12-09T10:00:00Z"'
refused_for "a Quickstart run older than the resumed run is refused" 'is not newer'
reset_qr; verdict_zip PASS "chart 0.96.0"
refused_for "a Quickstart run of another version is refused" 'did not pass for the published chart 0.97.0'
reset_qr; verdict_zip PASS "operator-chart-v0.97.0-rc.1"
refused_for "a Quickstart run of a candidate is refused" 'did not pass for the published chart'
reset_qr; verdict_zip FAIL "chart 0.97.0"
refused_for "a Quickstart run whose verdict failed is refused" 'did not pass for the published chart'
reset_qr; put "$QR_ARTIFACTS_KEY" '{"artifacts":[]}'
refused_for "a Quickstart run with no kept verdict is refused" 'kept no verdict'
reset_qr; rm "${work}/api/${QR_KEY}"
refused_for "a Quickstart run that does not exist is refused" 'does not exist'
check "a non-numeric quickstart_run is a usage error" 64 "$(run "$RUN" 'abc')"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
