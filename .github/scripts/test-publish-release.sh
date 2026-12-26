#!/usr/bin/env bash
# Tests for the release scripts: release-operator-chart.sh builds chart candidates in a
# throwaway repository (charts at 0.0.0, release candidate tags, a bare origin), and
# publish-release.sh publishes one of those candidates. crane, cosign, `helm push`, and
# `helm pull` are stubbed (a directory stands in for Harbor); `helm package` is the real
# one. The last section checks this repository itself: no chart or Kubemoot image
# version in git, and no workflow that commits a version.
# Usage: RELEASE_LIB=<release-actions>/release-lib.sh bash .github/scripts/test-publish-release.sh
#        (exit 0 = all passed; in CI the release-actions setup action sets RELEASE_LIB)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo_root="$(git -C "$here" rev-parse --show-toplevel)"
command -v helm >/dev/null || { echo "helm is required"; exit 1; }
[ -f "${RELEASE_LIB:-}" ] || { echo "RELEASE_LIB must point to release-lib.sh from kubemoot/release-actions"; exit 1; }
real_helm="$(command -v helm)"

failures=0
check() {
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi
}

root="$(mktemp -d)"
# Pushes into the scratch repositories start git's automatic gc in the background,
# which races the cleanup below ("Directory not empty"); the test needs no gc.
export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=gc.auto GIT_CONFIG_VALUE_0=0
trap 'rm -rf "$root"' EXIT
export LOG="${root}/calls.log" GHCR_STATE="${root}/ghcr" HARBOR_STATE="${root}/harbor" SIGNED_STATE="${root}/signed"
mkdir -p "${root}/bin" "$GHCR_STATE" "$HARBOR_STATE" "$SIGNED_STATE"
touch "$LOG"

# crane stub: Harbor digests are derived from the reference without its tag; a
# release-registry reference exists once copied (or planted by a test).
cat > "${root}/bin/crane" <<'EOF'
#!/usr/bin/env bash
# The real tool reads the secret it is given on stdin; a stub that exits first makes a
# caller's `echo secret | tool` fail with a broken pipe at random.
case " $* " in *" --password-stdin "*) cat > /dev/null ;; esac
echo "crane $*" >> "$LOG"
[ "$1" = "--insecure" ] && shift
args=("$@"); [ "${args[1]:-}" = "--insecure" ] && args=("${args[0]}" "${args[@]:2}")
case "${args[0]}" in
  auth) exit 0 ;;
  digest)
    ref="${args[1]}"
    case "$ref" in
      ghcr.test/*) f="$GHCR_STATE/$(echo "$ref" | tr '/:' '__')"; [ -f "$f" ] && cat "$f" && exit 0; exit 1 ;;
      *) echo "sha256:$(echo "${ref%:*}" | sha256sum | cut -d' ' -f1)" ;;
    esac ;;
  copy)
    dst="${args[2]}"; src="${args[1]}"
    echo "${src#*@}" > "$GHCR_STATE/$(echo "$dst" | tr '/:' '__')" ;;
  tag) exit 0 ;;
  manifest)
    # A candidate in Harbor is a multi-arch index of two platform manifests, derived from its
    # name; HARBOR_SINGLE=<name> makes that image a single-platform manifest, HARBOR_AMD_ONLY=<name>
    # an index of amd64 alone, HARBOR_NO_MANIFEST=1 makes every read fail.
    ref="${args[1]}"
    [ -z "${HARBOR_NO_MANIFEST:-}" ] || exit 1
    case "$ref" in
      harbor.test/kubemoot/*)
        name="${ref#harbor.test/kubemoot/}"; name="${name%%[@:]*}"
        child() { echo "sha256:$(echo "${name}$1" | sha256sum | cut -d' ' -f1)"; }
        if [ "${HARBOR_SINGLE:-}" = "$name" ]; then
          echo '{"schemaVersion":2,"layers":[]}'
        elif [ "${HARBOR_AMD_ONLY:-}" = "$name" ]; then
          printf '{"schemaVersion":2,"manifests":[{"digest":"%s","platform":{"os":"linux","architecture":"amd64"}}]}\n' "$(child amd64)"
        else
          printf '{"schemaVersion":2,"manifests":[{"digest":"%s","platform":{"os":"linux","architecture":"amd64"}},{"digest":"%s","platform":{"os":"linux","architecture":"arm64"}}]}\n' "$(child amd64)" "$(child arm64)"
        fi ;;
      *) exit 1 ;;
    esac ;;
esac
EOF
# cosign stub: a signature is a file in SIGNED_STATE named for the reference; verify
# finds it. COSIGN_FAIL makes signing a reference that contains it fail; COSIGN_BROKEN
# makes cosign not run.
cat > "${root}/bin/cosign" <<'EOF'
#!/usr/bin/env bash
case " $* " in *" --password-stdin "*) cat > /dev/null ;; esac
echo "cosign $*" >> "$LOG"
[ -z "${COSIGN_BROKEN:-}" ] || exit 127
case "$1" in
  version) printf 'GitVersion:    v3.0.2\nGitCommit:     test\n' ;;
  login) exit 0 ;;
  verify) [ -f "$SIGNED_STATE/$(echo "$2" | tr '/:@' '___')" ] ;;
  sign)
    ref="${*: -1}"
    [ -z "${COSIGN_FAIL:-}" ] || [[ "$ref" != *"${COSIGN_FAIL}"* ]] || exit 1
    touch "$SIGNED_STATE/$(echo "$ref" | tr '/:@' '___')" ;;
  *) exit 1 ;;
esac
EOF
# helm stub: push to Harbor stores the chart in HARBOR_STATE (HELM_PUSH_FAIL makes
# every push fail), push to the release registry records the package's digest under its
# reference; pull serves it from Harbor; everything else is the real helm.
cat > "${root}/bin/helm" <<EOF
#!/usr/bin/env bash
case "\$1" in
  registry) case " \$* " in *" --password-stdin "*) cat > /dev/null ;; esac; echo "helm \$*" >> "\$LOG"; exit 0 ;;
  push)
    echo "helm \$*" >> "\$LOG"
    [ -z "\${HELM_PUSH_FAIL:-}" ] || exit 1
    tgz=""; dest=""
    for a in "\$@"; do case "\$a" in *.tgz) tgz="\$a" ;; oci://*) dest="\$a" ;; esac; done
    case "\$dest" in
      oci://harbor.test/*) cp "\$tgz" "\$HARBOR_STATE/" ;;
      oci://ghcr.test/*)
        meta="\$(tar -xzOf "\$tgz" --wildcards '*/Chart.yaml' | sed -n 's/^name: //p; s/^version: //p' | head -n 2 | paste -sd:)"
        echo "sha256:\$(sha256sum "\$tgz" | cut -d' ' -f1)" > "\$GHCR_STATE/\$(echo "\${dest#oci://}/\${meta}" | tr '/:' '__')" ;;
    esac
    exit 0 ;;
  pull)
    version=""; dir=""
    while [ \$# -gt 0 ]; do
      case "\$1" in --version) version="\$2"; shift ;; --untardir) dir="\$2"; shift ;; esac
      shift
    done
    [ -f "\$HARBOR_STATE/kubemoot-operator-\${version}.tgz" ] || exit 1
    tar -xzf "\$HARBOR_STATE/kubemoot-operator-\${version}.tgz" -C "\$dir" ;;
  *) exec "${real_helm}" "\$@" ;;
esac
EOF
chmod +x "${root}/bin/crane" "${root}/bin/cosign" "${root}/bin/helm"
export PATH="${root}/bin:${PATH}"

# Fixture repository: both charts as git holds them.
git init -q --bare "${root}/origin.git"
git clone -q "${root}/origin.git" "${root}/repo" 2>/dev/null
cd "${root}/repo"
git config user.email test@example.com
git config user.name test
git checkout -q -b main
chart=operator/chart/kubemoot-operator
dash=dashboard/charts/kubemoot-dashboard
mkdir -p "$chart/templates" "$dash"
cat > "$chart/Chart.yaml" <<'EOF'
apiVersion: v2
name: kubemoot-operator
version: 0.0.0
appVersion: "0.0.0"
dependencies:
  - name: kubemoot-dashboard
    alias: dashboard
    version: ">=0.0.0-0"
    repository: file://../../../dashboard/charts/kubemoot-dashboard
    condition: dashboard.enabled
EOF
cat > "$chart/values.yaml" <<'EOF'
verify:
  image: test-runner:0.0.0
liaison:
  image: crew-liaison:0.0.0
config:
  images:
    agentRuntime: agent-runtime:0.0.0
    mcpGateway: mcp-gateway:0.0.0
    doclingServe: quay.io/docling-project/docling-serve-cpu:latest
dashboard:
  enabled: false
EOF
printf 'apiVersion: v2\nname: kubemoot-dashboard\nversion: 0.0.0\nappVersion: 0.0.0\n' > "$dash/Chart.yaml"
mkdir -p "$chart/dashboards"
echo '{"title": "Kubemoot Test"}' > "$chart/dashboards/kubemoot-test.json"
printf 'verify:\n  image: ghcr.io/kubemoot/test-runner:0.0.0\n' > "$dash/values.yaml"
# The release workflows the chart's pairing check reads (the fixture's commits are empty,
# so no image is ever behind its code here; test-chart-image-pairing.sh covers the check).
mkdir -p .github/workflows
for name in kubemoot-operator dashboard test-runner crew-liaison agent-runtime mcp-gateway; do
  printf 'name: Release %s\n\non:\n  push:\n    paths:\n      - %s/**\n' "$name" "$name" \
    > ".github/workflows/$([ "$name" = kubemoot-operator ] && echo release.yaml || echo "release-${name}.yaml")"
done
git add -A; git commit -q -m "chore: init"
for t in v0.343.40 agent-runtime-v0.342.31 mcp-gateway-v0.326.22-rc.5 mcp-gateway-v0.326.22 \
  test-runner-v0.46.2-rc.1 test-runner-v0.46.2 crew-liaison-v0.346.31 dashboard-v0.50.0 \
  operator-chart-v0.92.581-rc.3 operator-chart-v0.92.581; do
  git tag -a "$t" -m "$t"
done
c1_commit() { git commit -q --allow-empty -m "$1"; git rev-parse HEAD; }
c1=$(c1_commit "feat(runtime): stream tokens")
git tag -a agent-runtime-v0.342.32-rc.3 -m rc
c2=$(c1_commit "fix: code sandbox limit")
for t in code-sandbox-v0.16.32-rc.1 crew-liaison-v0.346.32-rc.0 v0.343.41-rc.2 dashboard-v0.50.1-rc.0 \
  test-runner-v0.46.3-rc.0 scheduling-mcp-v0.1.0-rc.2; do
  git tag -a "$t" -m rc
done
git push -q origin main --tags 2>/dev/null

export REGISTRY=harbor.test RELEASE_REGISTRY=ghcr.test/kubemoot
export HARBOR_USERNAME=u HARBOR_PASSWORD=p GHCR_USERNAME=u GHCR_TOKEN=t
# The release bot's token; the scripts move it out of the environment and use it only for git push.
export GH_APP_TOKEN=test-release-token
# The variables GitHub Actions sets for a job with id-token: write.
export ACTIONS_ID_TOKEN_REQUEST_URL=https://oidc.test ACTIONS_ID_TOKEN_REQUEST_TOKEN=t GITHUB_WORKFLOW_REF=kubemoot/kubemoot/.github/workflows/publish-release.yaml@refs/heads/main
run_chart() {
  : > "${root}/gh-$1"
  GITHUB_OUTPUT="${root}/gh-$1" OUT_DIR="${root}/chart-$1" bash "${here}/release-operator-chart.sh" > "${root}/chart-$1.log" 2>&1
}
gh_out() { sed -n "s/^$2=//p" "${root}/gh-$1"; }
in_tgz() { tar -xzOf "$1" "$2"; }
# dash_file TGZ FILE: FILE of the dashboard subchart inside an operator chart package,
# which embeds it as a directory or as a package of its own, depending on the helm version.
dash_file() {
  local sub
  local listing
  listing="$(tar -tzf "$1")"
  if grep -qx "kubemoot-operator/charts/kubemoot-dashboard/$2" <<<"$listing"; then
    in_tgz "$1" "kubemoot-operator/charts/kubemoot-dashboard/$2"
  else
    sub="$(grep -E '^kubemoot-operator/charts/kubemoot-dashboard-.*\.tgz$' <<<"$listing")"
    in_tgz "$1" "$sub" | tar -xzO "kubemoot-dashboard/$2"
  fi
}
remote_tag() { git ls-remote --tags origin "refs/tags/$1" | wc -l | tr -d ' '; }

# 1. A dry chart build: the versions come from the tags; nothing is pushed or committed.
DRY_RUN=true run_chart dry && status=0 || status=$?
check "dry chart build succeeds" 0 "$status"
[ "$status" -eq 0 ] || sed 's/^/    /' "${root}/chart-dry.log"
tgz="${root}/chart-dry/kubemoot-operator-0.92.582-rc.0.tgz"
check "the next candidate after a published one starts the next patch" 1 "$([ -f "$tgz" ] && echo 1 || echo 0)"
cv="$(in_tgz "$tgz" kubemoot-operator/values.yaml)"
check "chart appVersion is the latest operator candidate" 1 "$(in_tgz "$tgz" kubemoot-operator/Chart.yaml | grep -c '^appVersion: 0.343.41-rc.2$')"
check "pins the latest runtime candidate" 1 "$(grep -c 'agentRuntime: agent-runtime:0.342.32-rc.3$' <<<"$cv")"
check "pins the latest liaison candidate" 1 "$(grep -c 'image: crew-liaison:0.346.32-rc.0$' <<<"$cv")"
check "pins the latest test-runner candidate" 1 "$(grep -c 'image: test-runner:0.46.3-rc.0$' <<<"$cv")"
check "pins a published candidate as it is" 1 "$(grep -c 'mcpGateway: mcp-gateway:0.326.22-rc.5$' <<<"$cv")"
check "leaves a third-party image alone" 1 "$(grep -c 'docling-serve-cpu:latest$' <<<"$cv")"
check "no 0.0.0 left in the chart" 0 "$(tar -xzOf "$tgz" | grep -c ':0\.0\.0' || true)"
check "embeds the latest dashboard candidate" "0.50.1-rc.0|0.50.1-rc.0" \
  "$(dash_file "$tgz" Chart.yaml | sed -n 's/^version: //p')|$(dash_file "$tgz" Chart.yaml | sed -n 's/^appVersion: //p')"
check "dashboard public reference takes the latest final" 1 \
  "$(dash_file "$tgz" values.yaml | grep -c 'ghcr.io/kubemoot/test-runner:0.46.2$')"
check "dry build pushes no chart" 0 "$(grep -c '^helm push' "$LOG" || true)"
check "dry build pushes no tag" 0 "$(remote_tag operator-chart-v0.92.582-rc.0)"
check "dry build leaves git at 0.0.0" "" "$(git status --porcelain)"
check "dry build reports no release" false "$(gh_out dry released)"
check "a dry build reports a due candidate" true "$(gh_out dry will_release)"

# 2. The real build: the tag claims the version on HEAD, then the chart goes to Harbor.
DRY_RUN=false run_chart rc0 && status=0 || status=$?
check "chart build succeeds" 0 "$status"
check "tags the candidate on HEAD" "$c2" "$(git ls-remote origin refs/tags/operator-chart-v0.92.582-rc.0^{} | cut -f1)"
check "pushes the chart to Harbor" 1 "$([ -f "${HARBOR_STATE}/kubemoot-operator-0.92.582-rc.0.tgz" ] && echo 1 || echo 0)"
check "reports the release" "true|0.92.582-rc.0|0.46.3-rc.0" \
  "$(gh_out rc0 released)|$(gh_out rc0 chart_version)|$(gh_out rc0 test_runner)"
git fetch -q origin --tags
check "the tag records the versions" 1 \
  "$(git tag -l --format='%(contents:body)' operator-chart-v0.92.582-rc.0 | grep -c '^agent-runtime 0.342.32-rc.3$')"
check "the build commits nothing" "$c2" "$(git ls-remote origin refs/heads/main | cut -f1)"

# 3. Nothing changed: no new candidate. A forced build makes one.
DRY_RUN=false run_chart same && status=0 || status=$?
check "an unchanged chart builds nothing" "0|false|false" "${status}|$(gh_out same released)|$(gh_out same will_release)"
check "and pushes no chart" 1 "$(grep -c '^helm push' "$LOG")"
FORCE=true DRY_RUN=true run_chart force && status=0 || status=$?
check "a forced build makes the next candidate" 1 "$([ -f "${root}/chart-force/kubemoot-operator-0.92.582-rc.1.tgz" ] && echo 1 || echo 0)"

# 4. An image the chart does not pin does not rebuild it; a pinned one, or a chart
# source change, does.
c3=$(c1_commit "fix: later work not yet built")
git tag -a workspace-access-v0.342.33-rc.0 -m rc
git push -q origin main --tags 2>/dev/null
DRY_RUN=false run_chart standalone && status=0 || status=$?
check "a standalone image builds no chart" "0|false" "${status}|$(gh_out standalone released)"
# A runtime release that finished after the candidate was built, tagged on an older commit.
git tag -a agent-runtime-v0.342.33-rc.0 -m rc "$c1"
git push -q origin --tags 2>/dev/null
DRY_RUN=false run_chart rc1 && status=0 || status=$?
check "a new pinned candidate builds the next chart" "0|0.92.582-rc.1" "${status}|$(gh_out rc1 chart_version)"
check "with that candidate" 1 \
  "$(in_tgz "${root}/chart-rc1/kubemoot-operator-0.92.582-rc.1.tgz" kubemoot-operator/values.yaml | grep -c 'agent-runtime:0.342.33-rc.0$')"
echo "# a template" > "$chart/templates/notes.txt"
git add "$chart/templates/notes.txt"; git commit -q -m "feat: chart notes"
DRY_RUN=true run_chart source && status=0 || status=$?
check "a feat to the chart sources starts the next minor" "0|0.93.0-rc.0" "${status}|$(gh_out source chart_version)"
git reset -q --hard "$c3"

# 5. Unexpected inputs.
printf '    newThing: new-thing:0.0.0\n' >> "$chart/values.yaml"
git commit -q -am "feat: a component with no release yet"
DRY_RUN=false run_chart untagged && status=0 || status=$?
check "an image with no candidate fails" 1 "$status"
check "and names it" 1 "$(grep -c 'no rc new-thing-vX.Y.Z tag' "${root}/chart-untagged.log")"
check "and pushes no tag" 0 "$(remote_tag operator-chart-v0.92.582-rc.2)"
git reset -q --hard "$c3"
git tag -a crew-liaison-v0.346.33-rc.0 -m rc
git push -q origin --tags 2>/dev/null
: > "$LOG"
HELM_PUSH_FAIL=1 DRY_RUN=false run_chart pushfail && status=0 || status=$?
check "a failed chart push fails" 1 "$status"
check "after three attempts" 3 "$(grep -c '^helm push' "$LOG")"
check "and removes the tag it claimed" 0 "$(remote_tag operator-chart-v0.92.582-rc.2)"
check "locally too" "" "$(git tag -l operator-chart-v0.92.582-rc.2)"
git clone -q -b main "${root}/origin.git" "${root}/bare-tags" 2>/dev/null
(
  cd "${root}/bare-tags"
  git tag -l 'dashboard-v*' | xargs git tag -d >/dev/null
  DRY_RUN=true OUT_DIR="${root}/chart-nodash" bash "${here}/release-operator-chart.sh" > "${root}/chart-nodash.log" 2>&1
) && status=0 || status=$?
check "no dashboard candidate fails" 1 "$status"
(
  cd "${root}/bare-tags"
  git tag -l 'operator-chart-v*' | xargs git tag -d >/dev/null
  git -c user.name=test -c user.email=test@example.com tag -a dashboard-v0.50.1-rc.0 -m rc
  DRY_RUN=true OUT_DIR="${root}/chart-nochart" bash "${here}/release-operator-chart.sh" > "${root}/chart-nochart.log" 2>&1
) && status=0 || status=$?
check "no chart candidate to count from fails" "1|1" "${status}|$(grep -c 'no final operator-chart-v' "${root}/chart-nochart.log")"
(
  cd "${root}/bare-tags"
  unset REGISTRY
  DRY_RUN=false OUT_DIR="${root}/chart-noreg" bash "${here}/release-operator-chart.sh" > /dev/null 2>&1
) && status=0 || status=$?
check "a real build needs a registry" 1 "$status"

# 6. Publishing the first candidate (operator-chart-v0.92.582-rc.0, built in 2).
run_publish() {
  : > "${root}/gh-publish-$1"
  GITHUB_OUTPUT="${root}/gh-publish-$1" OUT_DIR="${root}/out-$1" bash "${here}/publish-release.sh" > "${root}/run-$1.log" 2>&1
}
cand=operator-chart-v0.92.582-rc.0
# mcp-gateway 0.326.22 was published before: GHCR holds the candidate's digest.
crane digest --insecure harbor.test/kubemoot/mcp-gateway:x > "${GHCR_STATE}/ghcr.test_kubemoot_mcp-gateway_0.326.22"
: > "$LOG"
DRY_RUN=true RC_TAG="$cand" run_publish dry && status=0 || status=$?
check "the publish dry run succeeds" 0 "$status"
[ "$status" -eq 0 ] || sed 's/^/    /' "${root}/run-dry.log"
out="$(cat "${root}/run-dry.log")"
check "plans the operator image" 1 "$(grep -c 'image kubemoot-operator: 0.343.41-rc.2 .* -> 0.343.41' <<<"$out")"
check "plans the runtime the candidate ran, not a later one" 1 "$(grep -c 'image agent-runtime: 0.342.32-rc.3 .* -> 0.342.32' <<<"$out")"
check "plans the liaison pin" 1 "$(grep -c 'image crew-liaison: 0.346.32-rc.0' <<<"$out")"
check "plans the test-runner pin" 1 "$(grep -c 'image test-runner: 0.46.3-rc.0' <<<"$out")"
check "plans the dashboard subchart" 1 "$(grep -c 'image dashboard: 0.50.1-rc.0' <<<"$out")"
check "plans a standalone image" 1 "$(grep -c 'image code-sandbox: 0.16.32-rc.1' <<<"$out")"
check "plans scheduling-mcp with the standalone images" 1 "$(grep -c 'image scheduling-mcp: 0.1.0-rc.2 .* -> 0.1.0' <<<"$out")"
check "skips a standalone candidate newer than the chart candidate" 0 "$(grep -c 'image workspace-access' <<<"$out" || true)"
check "a published pin is not published again" 1 "$(grep -c 'image mcp-gateway: .*already published' <<<"$out")"
check "dry run copies nothing" 0 "$(grep -c '^crane copy' "$LOG" || true)"
check "dry run pushes no chart" 0 "$(grep -c '^helm push' "$LOG" || true)"
check "dry run creates no tag" "" "$(git tag -l 'operator-chart-v0.92.582')"
check "dry run checks cosign and the signing identity" 1 \
  "$(grep -c '^signing: cosign v3.0.2, identity https://github.com/kubemoot/kubemoot/.github/workflows/publish-release.yaml@refs/heads/main, issuer https://token.actions.githubusercontent.com$' <<<"$out")"
check "dry run plans signing every image by digest" 8 "$(grep -cE '^sign ghcr.test/kubemoot/[a-z-]+@sha256:[0-9a-f]{64} \(dry run: not signed\)$' <<<"$out")"
check "dry run plans signing the chart" 1 "$(grep -c '^sign ghcr.test/kubemoot/charts/kubemoot-operator@.*(dry run: not signed)$' <<<"$out")"
check "dry run signs nothing" 0 "$(grep -cE '^cosign (sign|login)' "$LOG" || true)"
check "dry run records no signed subject" "[]" "$(sed -n 's/^subjects=//p' "${root}/gh-publish-dry")"
check "dry run maps no provenance" 0 "$(wc -l < "${root}/out-dry/provenance.tsv" | tr -d ' ')"
tgz="${root}/out-dry/kubemoot-operator-0.92.582.tgz"
check "packages the final operator chart" 1 "$([ -f "$tgz" ] && echo 1 || echo 0)"
values="$(in_tgz "$tgz" kubemoot-operator/values.yaml)"
check "final chart pins the runtime's final" 1 "$(grep -c 'agent-runtime:0.342.32$' <<<"$values")"
check "final chart pins the test-runner's final" 1 "$(grep -c 'image: test-runner:0.46.3$' <<<"$values")"
check "final chart pins the published gateway's final" 1 "$(grep -c 'mcp-gateway:0.326.22$' <<<"$values")"
check "final chart pins no candidate" 0 "$(tar -xzOf "$tgz" | grep -c -- '-rc\.' || true)"
check "final chart pins no 0.0.0" 0 "$(tar -xzOf "$tgz" | grep -c ':0\.0\.0' || true)"
check "final chart appVersion" 1 "$(in_tgz "$tgz" kubemoot-operator/Chart.yaml | grep -cE '^appVersion: 0.343.41$')"
check "final chart embeds the final dashboard" "0.50.1|0.50.1" \
  "$(dash_file "$tgz" Chart.yaml | sed -n 's/^version: //p')|$(dash_file "$tgz" Chart.yaml | sed -n 's/^appVersion: //p')"
check "final dashboard keeps the candidate's public test-runner" 1 "$(dash_file "$tgz" values.yaml | grep -c 'test-runner:0.46.2$')"
check "notes list the feature" 1 "$(grep -c '^- Stream tokens (' "${root}/out-dry/notes.md")"
check "notes stop at the candidate" 0 "$(grep -c 'later work' "${root}/out-dry/notes.md" || true)"

# 7. Unexpected inputs to the release.
# A candidate that lacks a platform is refused before anything is copied or signed.
: > "$LOG"
HARBOR_SINGLE=kubemoot-operator DRY_RUN=true RC_TAG="$cand" run_publish single && status=0 || status=$?
check "a candidate that is a single-platform manifest is refused" 1 "$status"
check "with the platform it lacks named" 1 "$(grep -c 'kubemoot-operator@sha256:.* lists \[\] and no linux/amd64' "${root}/run-single.log")"
check "and nothing is copied" 0 "$(grep -c '^crane copy' "$LOG" || true)"
: > "$LOG"
HARBOR_AMD_ONLY=agent-runtime DRY_RUN=true RC_TAG="$cand" run_publish amdonly && status=0 || status=$?
check "an index with amd64 alone is refused" 1 "$status"
check "naming arm64 as the missing platform" 1 "$(grep -c 'agent-runtime@sha256:.* lists \[linux/amd64\] and no linux/arm64' "${root}/run-amdonly.log")"
check "and nothing is copied or signed" 0 "$(grep -cE '^(crane copy|cosign sign)' "$LOG" || true)"
HARBOR_NO_MANIFEST=1 DRY_RUN=true RC_TAG="$cand" run_publish nomanifest && status=0 || status=$?
check "an unreadable candidate manifest is refused" 1 "$status"
cp "${here}/check-multiarch.exceptions" "${root}/exceptions.keep"
printf 'agent-runtime|test exception\n' >> "${here}/check-multiarch.exceptions"
HARBOR_SINGLE=agent-runtime DRY_RUN=true RC_TAG="$cand" run_publish excepted && status=0 || status=$?
cp "${root}/exceptions.keep" "${here}/check-multiarch.exceptions"
check "an image the exceptions file lists may stay single-platform" 0 "$status"
check "and has no platform manifests to attest" 0 "$(grep -c "^sign ghcr.test/kubemoot/agent-runtime@.* (dry run: child of " "${root}/run-excepted.log" || true)"
: > "$LOG"

DRY_RUN=true RC_TAG=v9.9.9-rc.1 run_publish badtag && status=0 || status=$?
check "refuses an unknown tag" 1 "$status"
DRY_RUN=true RC_TAG=v0.343.40 run_publish final && status=0 || status=$?
check "refuses a final tag as input" 1 "$status"
echo "sha256:someotherdigest" > "${GHCR_STATE}/ghcr.test_kubemoot_agent-runtime_0.342.32"
DRY_RUN=true RC_TAG="$cand" run_publish clash && status=0 || status=$?
check "refuses a published version with another digest" 1 "$status"
check "names the clash" 1 "$(grep -c 'exists with digest' "${root}/run-clash.log")"
rm "${GHCR_STATE}/ghcr.test_kubemoot_agent-runtime_0.342.32"
mv "${HARBOR_STATE}/kubemoot-operator-0.92.582-rc.0.tgz" "${root}/held.tgz"
DRY_RUN=true RC_TAG="$cand" run_publish nochart && status=0 || status=$?
check "refuses a candidate Harbor does not hold" "1|1" "${status}|$(grep -c 'cannot read the candidate' "${root}/run-nochart.log")"
mv "${root}/held.tgz" "${HARBOR_STATE}/kubemoot-operator-0.92.582-rc.0.tgz"

# A dry run in GitHub Actions without id-token: write fails: signing is not wired.
GITHUB_ACTIONS=true ACTIONS_ID_TOKEN_REQUEST_URL='' DRY_RUN=true RC_TAG="$cand" run_publish nooidc && status=0 || status=$?
check "a dry run without an OIDC token fails" "1|1" "${status}|$(grep -c 'needs permissions id-token: write' "${root}/run-nooidc.log")"
: > "$LOG"
ACTIONS_ID_TOKEN_REQUEST_URL='' DRY_RUN=false RC_TAG="$cand" run_publish nooidcreal && status=0 || status=$?
check "a real run without an OIDC token fails before publishing" "1|0" "${status}|$(grep -c '^crane copy' "$LOG" || true)"
COSIGN_BROKEN=1 DRY_RUN=true RC_TAG="$cand" run_publish nocosign && status=0 || status=$?
check "a run where cosign does not run fails" "1|1" "${status}|$(grep -c 'cosign is required' "${root}/run-nocosign.log")"
: > "$LOG"
GHCR_TOKEN='' DRY_RUN=false RC_TAG="$cand" run_publish notoken && status=0 || status=$?
check "a real run without a registry token fails before publishing" "1|0" "${status}|$(grep -c '^crane copy' "$LOG" || true)"
: > "$LOG"
GH_APP_TOKEN='' DRY_RUN=false RC_TAG="$cand" run_publish nomint && status=0 || status=$?
check "a real run without the release token fails before publishing" "1|0|1" "${status}|$(grep -c '^crane copy' "$LOG" || true)|$(grep -c 'no release token' "${root}/run-nomint.log")"
: > "$LOG"
GHCR_USERNAME='' GHCR_TOKEN='' DRY_RUN=true RC_TAG="$cand" run_publish dryntoken && status=0 || status=$?
check "a dry run needs no registry token and pushes nothing" "0|0" "${status}|$(grep -c '^crane copy' "$LOG" || true)"

# A signing failure stops the release before any tag, so no GitHub Release is written.
# The registry state is restored afterwards so the real release below starts clean.
cp -a "$GHCR_STATE" "${root}/ghcr-held"
for target in agent-runtime charts/kubemoot-operator; do
  : > "$LOG"
  COSIGN_FAIL="$target" DRY_RUN=false RC_TAG="$cand" run_publish "signfail-${target##*/}" && status=0 || status=$?
  check "a failure signing ${target} fails the release" "1|1" \
    "${status}|$(grep -c "signing ghcr.test/kubemoot/${target}@sha256:.* failed" "${root}/run-signfail-${target##*/}.log")"
  check "and pushes no final tag" 0 "$(git ls-remote --tags origin 'refs/tags/*' | grep -cE 'refs/tags/(operator-chart-v0.92.582|v0.343.41|agent-runtime-v0.342.32)$' || true)"
  check "and names no GitHub Release" 0 "$(wc -l < "${root}/out-signfail-${target##*/}/releases.tsv" | tr -d ' ')"
done
check "a chart signing failure comes after the chart push" 2 "$(grep -c '^helm push' "$LOG")"
check "signs an image an earlier release published when it carries no signature" 1 \
  "$(grep -c '^cosign sign --yes --recursive ghcr.test/kubemoot/mcp-gateway@' "$LOG")"
check "a rerun does not sign again what the failed run signed" 0 \
  "$(grep -c '^cosign sign --yes --recursive ghcr.test/kubemoot/kubemoot-operator@' "$LOG" || true)"
check "but still records it for the provenance, with its two platform manifests" 3 \
  "$(grep -c '^ghcr.test/kubemoot/kubemoot-operator	' "${root}/out-signfail-kubemoot-operator/subjects.tsv")"
rm -rf "$GHCR_STATE" "$SIGNED_STATE"; mv "${root}/ghcr-held" "$GHCR_STATE"; mkdir -p "$SIGNED_STATE"
# mcp-gateway, published by an earlier release, carries that release's signature.
touch "${SIGNED_STATE}/$(echo "ghcr.test/kubemoot/mcp-gateway@$(crane digest --insecure harbor.test/kubemoot/mcp-gateway:x)" | tr '/:@' '___')"

# 7b. Candidate mode: the candidate is published as itself, for testing, and not as a
# release. The registry state is restored afterwards so the real release below starts clean.
cp -a "$GHCR_STATE" "${root}/ghcr-held"; cp -a "$SIGNED_STATE" "${root}/signed-held"
rc_version=0.92.582-rc.0
ghcr_chart="${GHCR_STATE}/ghcr.test_kubemoot_charts_kubemoot-operator_${rc_version}"
tags_before="$(git ls-remote --tags origin | wc -l | tr -d ' ')"
: > "$LOG"
# A candidate ignores the highlights, so a file for another release does not stop it.
mkdir -p .github
printf '<!-- release: 0.1.0 -->\nStale.\n' > .github/release-highlights.md
PUBLISH_CANDIDATE=true DRY_RUN=true RC_TAG="$cand" run_publish candhl && status=0 || status=$?
check "a candidate run ignores highlights of another release" "0|0" \
  "${status}|$(grep -c '^Stale\.$' "${root}/out-candhl/notes.md" || true)"
rm -f .github/release-highlights.md
GITHUB_REPOSITORY='' PUBLISH_CANDIDATE=true DRY_RUN=true RC_TAG="$cand" run_publish canddry && status=0 || status=$?
check "a candidate dry run succeeds" 0 "$status"
[ "$status" -eq 0 ] || sed 's/^/    /' "${root}/run-canddry.log"
out="$(cat "${root}/run-canddry.log")"
check "plans every image under its candidate version" "1|1" \
  "$(grep -c 'image agent-runtime: 0.342.32-rc.3 .* -> 0.342.32-rc.3$' <<<"$out")|$(grep -c 'image kubemoot-operator: 0.343.41-rc.2 .* -> 0.343.41-rc.2$' <<<"$out")"
check "plans no final tag" 1 "$(grep -c '^Final tags: none$' <<<"$out")"
check "a candidate dry run copies, pushes and signs nothing" "0|0|0" \
  "$(grep -c '^crane copy' "$LOG" || true)|$(grep -c '^helm push' "$LOG" || true)|$(grep -cE '^cosign (sign|login)' "$LOG" || true)"
ctgz="${root}/out-canddry/kubemoot-operator-${rc_version}.tgz"
check "packages the chart at the candidate's own version" "1|${rc_version}|0.343.41-rc.2" \
  "$([ -f "$ctgz" ] && echo 1 || echo 0)|$(in_tgz "$ctgz" kubemoot-operator/Chart.yaml | sed -n 's/^version: //p')|$(in_tgz "$ctgz" kubemoot-operator/Chart.yaml | sed -n 's/^appVersion: //p' | tr -d '"')"
cvalues="$(in_tgz "$ctgz" kubemoot-operator/values.yaml)"
check "the candidate chart pins the candidate images it ran" "1|1|0" \
  "$(grep -c 'agent-runtime:0.342.32-rc.3$' <<<"$cvalues")|$(grep -c 'image: test-runner:0.46.3-rc.0$' <<<"$cvalues")|$(tar -xzOf "$ctgz" | grep -c ':0\.0\.0' || true)"
check "its dashboard subchart is the candidate's too" "0.50.1-rc.0" "$(dash_file "$ctgz" Chart.yaml | sed -n 's/^version: //p')"
check "it releases no vllm chart" 0 "$(find "${root}/out-canddry" -name 'kubemoot-vllm-*' | wc -l | tr -d ' ')"
check "names a prerelease on the candidate's own tag" "${cand}|Kubemoot ${rc_version} (release candidate)|notes.md" \
  "$(tr '\t' '|' < "${root}/out-canddry/releases.tsv")"
check "notes are one paragraph naming the candidate (no link without a repository)" "1|1" \
  "$(wc -l < "${root}/out-canddry/notes.md" | tr -d ' ')|$(grep -c "^Release candidate ${rc_version} of Kubemoot 0.92.582, published for testing. It is not a release.$" "${root}/out-canddry/notes.md" || true)"
GITHUB_SERVER_URL=https://github.com GITHUB_REPOSITORY=kubemoot/kubemoot PUBLISH_CANDIDATE=true DRY_RUN=true RC_TAG="$cand" run_publish canddry2 >/dev/null 2>&1 || true
check "the commit link names the repository" 1 \
  "$(grep -c "^Release candidate .* Commits: https://github.com/kubemoot/kubemoot/compare/operator-chart-v0.92.581\.\.\.${cand}$" "${root}/out-canddry2/notes.md" || true)"

# Unexpected inputs: a final that exists, a candidate already published, a broken signing setup.
git tag -a operator-chart-v0.92.582 -m final "$c2"
PUBLISH_CANDIDATE=true DRY_RUN=true RC_TAG="$cand" run_publish candfinal && status=0 || status=$?
check "refuses a candidate whose final exists" "1|1" "${status}|$(grep -c 'operator-chart-v0.92.582 is already released' "${root}/run-candfinal.log")"
git tag -d operator-chart-v0.92.582 >/dev/null
echo "sha256:$(printf 'x%.0s' {1..1} | sha256sum | cut -d' ' -f1)" > "$ghcr_chart"
PUBLISH_CANDIDATE=true DRY_RUN=true RC_TAG="$cand" run_publish candpub && status=0 || status=$?
check "refuses a candidate already published, in a dry run too" "1|1" "${status}|$(grep -c "candidate ${rc_version} is already published" "${root}/run-candpub.log")"
rm -f "$ghcr_chart"
: > "$LOG"
PUBLISH_CANDIDATE=true COSIGN_BROKEN=1 DRY_RUN=false RC_TAG="$cand" run_publish candnocosign && status=0 || status=$?
check "a candidate run where cosign does not run copies nothing" "1|0" "${status}|$(grep -c '^crane copy' "$LOG" || true)"
PUBLISH_CANDIDATE=true DRY_RUN=true RC_TAG=v0.343.40 run_publish candfinaltag && status=0 || status=$?
check "a candidate run refuses a final tag as input" 1 "$status"

# The real candidate run.
: > "$LOG"
PUBLISH_CANDIDATE=true DRY_RUN=false RC_TAG="$cand" run_publish candreal && status=0 || status=$?
check "the candidate release succeeds" 0 "$status"
[ "$status" -eq 0 ] || sed 's/^/    /' "${root}/run-candreal.log"
check "copies each image by digest to its candidate tag" "$(grep -c '^crane copy' "$LOG")|$(grep '^crane copy' "$LOG" | grep -c '@sha256:.* ghcr.test/kubemoot/[a-z-]*:[0-9.]*-rc\.[0-9]*$')" \
  "$(grep -c '^image ' "${root}/run-candreal.log")|$(grep '^crane copy' "$LOG" | grep -c '@sha256:.* ghcr.test/kubemoot/[a-z-]*:[0-9.]*-rc\.[0-9]*$')"
check "copies the runtime to its own candidate version" 1 "$(grep -c '^crane copy .* ghcr.test/kubemoot/agent-runtime:0.342.32-rc.3$' "$LOG")"
check "tags nothing in Harbor" 0 "$(grep -c '^crane tag' "$LOG" || true)"
check "pushes the chart to the release registry only" "1|1" \
  "$(grep -c '^helm push' "$LOG")|$(grep -c '^helm push .*oci://ghcr.test/kubemoot/charts$' "$LOG")"
check "leaves the candidate chart in Harbor as it was" 1 "$(tar -xzOf "${HARBOR_STATE}/kubemoot-operator-${rc_version}.tgz" kubemoot-operator/Chart.yaml | grep -c '^version: 0.92.582-rc.0$')"
check "the published candidate chart is in the release registry" 1 "$([ -f "$ghcr_chart" ] && echo 1 || echo 0)"
check "creates no tag" "$tags_before" "$(git ls-remote --tags origin | wc -l | tr -d ' ')"
csigned="$(sed -nE 's#^cosign sign --yes --recursive ghcr.test/kubemoot/([a-z-]+@sha256:[0-9a-f]+)$#\1#p' "$LOG" | sort)"
ccopied="$(sed -nE 's#^crane copy --insecure harbor.test/kubemoot/([a-z-]+@sha256:[0-9a-f]+) .*#\1#p' "$LOG" | grep -v '^mcp-gateway@' | sort)"
# mcp-gateway carries a signature already (planted above, as an earlier release's): not signed again.
check "signs every image it copied, by digest, as for a final" "$ccopied" "$csigned"
check "signs the chart by digest" 1 \
  "$(grep -cx "cosign sign --yes --recursive ghcr.test/kubemoot/charts/kubemoot-operator@$(cat "$ghcr_chart")" "$LOG")"
check "records every signed artifact for the provenance: each image's index and two platform manifests, and the chart" "$(($(grep -c '^image ' "${root}/run-candreal.log") * 3 + 1))" \
  "$(wc -l < "${root}/out-candreal/subjects.tsv" | tr -d ' ')"
check "outputs the candidate's version as the chart version" "${rc_version}" "$(sed -n 's/^chart_version=//p' "${root}/gh-publish-candreal")"
check "maps the provenance to the candidate's release" "$(awk -F'\t' -v t="$cand" -v v="$rc_version" '{ print t "|kubemoot_" v ".intoto.jsonl|" $1 "|" $2 }' "${root}/out-candreal/subjects.tsv")" \
  "$(tr '\t' '|' < "${root}/out-candreal/provenance.tsv")"
check "attaches the chart's dashboards to the candidate's release" "${cand}|dashboards/kubemoot-test.json" "$(tr '\t' '|' < "${root}/out-candreal/assets.tsv")"
PUBLISH_CANDIDATE=true DRY_RUN=false RC_TAG="$cand" run_publish candagain && status=0 || status=$?
check "the same candidate is not published twice" "1|1" "${status}|$(grep -c "candidate ${rc_version} is already published" "${root}/run-candagain.log")"
# The final of the same version still works: its images are copied by digest to the final tags,
# and the candidate's tags stay.
: > "$LOG"
DRY_RUN=true RC_TAG="$cand" run_publish candthenfinal && status=0 || status=$?
check "a final dry run after the published candidate succeeds" "0|1" \
  "${status}|$(grep -c 'image agent-runtime: 0.342.32-rc.3 .* -> 0.342.32$' "${root}/run-candthenfinal.log")"
check "and its chart is the final version" 1 "$([ -f "${root}/out-candthenfinal/kubemoot-operator-0.92.582.tgz" ] && echo 1 || echo 0)"
check "the candidate's image is still there" 1 "$([ -f "${GHCR_STATE}/ghcr.test_kubemoot_agent-runtime_0.342.32-rc.3" ] && echo 1 || echo 0)"
rm -rf "$GHCR_STATE" "$SIGNED_STATE"; mv "${root}/ghcr-held" "$GHCR_STATE"; mv "${root}/signed-held" "$SIGNED_STATE"
: > "$LOG"

# 8. The real release.
: > "$LOG"
DRY_RUN=false RC_TAG="$cand" run_publish real && status=0 || status=$?
check "the release succeeds" 0 "$status"
[ "$status" -eq 0 ] || sed 's/^/    /' "${root}/run-real.log"
git fetch -q origin --tags
check "chart final tag on the candidate commit" "$c2" "$(git rev-list -n 1 operator-chart-v0.92.582 2>/dev/null)"
check "component final tag on its candidate commit" "$c1" "$(git rev-list -n 1 agent-runtime-v0.342.32 2>/dev/null)"
check "operator final tag" "$c2" "$(git rev-list -n 1 v0.343.41 2>/dev/null)"
check "standalone scheduling-mcp final tag on its candidate commit" "$c2" "$(git rev-list -n 1 scheduling-mcp-v0.1.0 2>/dev/null)"
check "notes of the real run start at the previous release" 1 "$(grep -c '^## Changes since operator-chart-v0.92.581' "${root}/out-real/notes.md")"
check "names the GitHub Release" "operator-chart-v0.92.582|Kubemoot 0.92.582|notes.md" "$(tr '\t' '|' < "${root}/out-real/releases.tsv")"
check "attaches the chart's dashboards to it" "operator-chart-v0.92.582|dashboards/kubemoot-test.json|Kubemoot Test" \
  "$(tr '\t' '|' < "${root}/out-real/assets.tsv")|$(jq -r .title "${root}/out-real/dashboards/kubemoot-test.json")"
check "leaves no scratch worktree" 1 "$(git worktree list | wc -l | tr -d ' ')"
check "copies seven images" 7 "$(grep -c '^crane copy' "$LOG")"
check "copies by digest" 7 "$(grep '^crane copy' "$LOG" | grep -c '@sha256:')"
check "pushes the chart to both registries" 2 "$(grep -c '^helm push' "$LOG")"
check "logs cosign in to the release registry" 1 "$(grep -c '^cosign login ghcr.test -u u --password-stdin$' "$LOG")"
copied="$(sed -nE 's#^crane copy --insecure harbor.test/kubemoot/([a-z-]+@sha256:[0-9a-f]+) .*#\1#p' "$LOG" | sort)"
signed="$(sed -nE 's#^cosign sign --yes --recursive ghcr.test/kubemoot/([a-z-]+@sha256:[0-9a-f]+)$#\1#p' "$LOG" | sort)"
check "signs every image it publishes, by the digest it copied" "$copied" "$signed"
check "signs seven images" 7 "$(wc -l <<<"$signed" | tr -d ' ')"
check "does not sign again an image signed by an earlier release" 0 "$(grep -c '^cosign sign --yes --recursive ghcr.test/kubemoot/mcp-gateway@' "$LOG" || true)"
check "nor records it for the provenance" 0 "$(grep -c 'mcp-gateway' "${root}/out-real/subjects.tsv" || true)"
check "signs the chart by the digest the release registry holds" 1 \
  "$(grep -cx "cosign sign --yes --recursive ghcr.test/kubemoot/charts/kubemoot-operator@$(cat "${GHCR_STATE}/ghcr.test_kubemoot_charts_kubemoot-operator_0.92.582")" "$LOG")"
check "signs nothing by tag" 0 "$(grep '^cosign sign' "$LOG" | grep -vc '@sha256:' || true)"
check "records each signed artifact for the provenance: seven images of three digests, and the chart" 22 "$(wc -l < "${root}/out-real/subjects.tsv" | tr -d ' ')"
check "outputs them as the attest matrix" "22|ghcr.test/kubemoot/charts/kubemoot-operator" \
  "$(sed -n 's/^subjects=//p' "${root}/gh-publish-real" | python3 -c 'import json,sys; s=json.load(sys.stdin); print(len(s), s[-1]["name"], sep="|")')"
check "maps every signed artifact's provenance to the one GitHub Release" \
  "$(awk -F'\t' '{ print "operator-chart-v0.92.582|kubemoot_0.92.582.intoto.jsonl|" $1 "|" $2 }' "${root}/out-real/subjects.tsv")" \
  "$(tr '\t' '|' < "${root}/out-real/provenance.tsv")"

# 8a. A multi-arch image: the index and each platform manifest are recorded, one attestation each,
# and an image that lacks a platform is refused before anything is copied.
op_index="$(crane digest --insecure harbor.test/kubemoot/kubemoot-operator:0.343.41-rc.2)"
op_children="$(crane manifest --insecure "harbor.test/kubemoot/kubemoot-operator@${op_index}" | jq -r '.manifests[].digest' | sort)"
check "the operator image's subjects are its index and its two platform manifests" "$(printf '%s\n' "$op_index" "$op_children" | sort | paste -sd' ')" \
  "$(awk -F'\t' '$1 == "ghcr.test/kubemoot/kubemoot-operator" { print $2 }' "${root}/out-real/subjects.tsv" | sort | paste -sd' ')"
check "an index lists two platform manifests" 2 "$(wc -l <<<"$op_children" | tr -d ' ')"
check "the platform manifests differ from the index" 0 "$(grep -c "^${op_index}\$" <<<"$op_children" || true)"
check "the dry run lists each platform manifest it would attest" 2 \
  "$(grep -c "^sign ghcr.test/kubemoot/kubemoot-operator@sha256:.* (dry run: child of " "${root}/run-dry.log")"
# 8b. The dashboard assets on their own: a broken dashboard stops the run, a chart
# without dashboards attaches none, and a rerun leaves no stale file behind.
dash_assets() {
  # shellcheck disable=SC2016 # expanded by the inner bash
  REGISTRY=harbor.test RELEASE_REGISTRY=ghcr.test OUT_DIR="${root}/assets-$1" \
    bash -c 'source "$1"; RL_CHECKOUT="$2"; write_dashboard_assets operator-chart-v1.0.0' \
    _ "${here}/publish-release.sh" "${root}/checkout-$1" > "${root}/assets-$1.log" 2>&1
}
mkdir -p "${root}/checkout-broken/${chart}/dashboards"
echo '{"title": ' > "${root}/checkout-broken/${chart}/dashboards/kubemoot-broken.json"
dash_assets broken && status=0 || status=$?
check "a broken dashboard fails the run" "1|1" \
  "$((status != 0))|$(grep -c 'dashboard kubemoot-broken.json is not valid JSON' "${root}/assets-broken.log")"
mkdir -p "${root}/checkout-none/${chart}"
dash_assets none && status=0 || status=$?
check "a chart without dashboards attaches none" "0|0" "${status}|$(wc -l < "${root}/assets-none/assets.tsv" | tr -d ' ')"
mkdir -p "${root}/assets-stale/dashboards" "${root}/checkout-stale/${chart}/dashboards"
echo '{}' > "${root}/assets-stale/dashboards/kubemoot-old.json"
echo '{}' > "${root}/checkout-stale/${chart}/dashboards/kubemoot-new.json"
dash_assets stale && status=0 || status=$?
check "a rerun keeps only the chart's dashboards" "0|kubemoot-new.json" \
  "${status}|$(find "${root}/assets-stale/dashboards" -type f -printf '%f\n' | paste -sd' ')"

# 9. A second release of the same candidate is refused; the next chart candidate
# starts the next patch.
DRY_RUN=false RC_TAG="$cand" run_publish again && status=0 || status=$?
check "refuses a candidate already released" 1 "$status"
check "says it is released" 1 "$(grep -c 'already released' "${root}/run-again.log")"
git checkout -q main; git reset -q --hard "$c3"
DRY_RUN=true run_chart after && status=0 || status=$?
check "after a release the next candidate starts the next patch" "0|0.92.583-rc.0" "${status}|$(gh_out after chart_version)"

# 10. A candidate built before the versions moved to the tags: git at its commit holds
# the real versions, and the chart in Harbor was packaged from them.
sed -i 's/^version: 0.0.0/version: 0.92.583-rc.0/; s/^appVersion: "0.0.0"/appVersion: "0.343.41-rc.2"/' "$chart/Chart.yaml"
sed -i 's/^version: 0.0.0/version: 0.50.1-rc.0/; s/^appVersion: 0.0.0/appVersion: 0.50.1-rc.0/' "$dash/Chart.yaml"
sed -i 's/test-runner:0.0.0/test-runner:0.46.3-rc.0/; s/crew-liaison:0.0.0/crew-liaison:0.346.33-rc.0/;
  s/agent-runtime:0.0.0/agent-runtime:0.342.33-rc.0/; s/mcp-gateway:0.0.0/mcp-gateway:0.326.22-rc.5/' "$chart/values.yaml"
sed -i 's/test-runner:0.0.0/test-runner:0.46.2/' "$dash/values.yaml"
git commit -q -am "chore: update pins, operator chart to v0.92.583-rc.0 [skip ci]"
git tag -a operator-chart-v0.92.583-rc.0 -m rc
git push -q origin main --tags 2>/dev/null
"$real_helm" package --dependency-update "$chart" --destination "$HARBOR_STATE" >/dev/null
git checkout -q -- . 2>/dev/null || true
rm -rf "$chart/charts" "$chart/Chart.lock"
DRY_RUN=true RC_TAG=operator-chart-v0.92.583-rc.0 run_publish old && status=0 || status=$?
check "publishes a candidate built before the migration" 0 "$status"
[ "$status" -eq 0 ] || sed 's/^/    /' "${root}/run-old.log"
tgz="${root}/out-old/kubemoot-operator-0.92.583.tgz"
values="$(in_tgz "$tgz" kubemoot-operator/values.yaml 2>/dev/null || true)"
check "with the finals of its pins" "1|1" \
  "$(grep -c 'agent-runtime:0.342.33$' <<<"$values")|$(grep -c 'crew-liaison:0.346.33$' <<<"$values")"
check "and no candidate left" 0 "$(tar -xzOf "$tgz" 2>/dev/null | grep -c -- '-rc\.' || true)"

# 10b. The kubemoot-vllm chart releases beside the operator chart when it has a candidate
# that is not yet published. It references no Kubemoot image, so it pins nothing.
cd "${root}/repo"
git checkout -q main
mkdir -p vllm/charts
cp -R "${repo_root}/vllm/charts/kubemoot-vllm" vllm/charts/
git add vllm
git commit -q -m "feat(vllm): the kubemoot-vllm chart"
vllm_commit=$(git rev-parse HEAD)
git tag -a vllm-chart-v0.1.0-rc.0 -m rc
git commit -q --allow-empty -m "feat: later work, not in the vllm chart"
git push -q origin main --tags 2>/dev/null
DRY_RUN=true RC_TAG=latest run_publish vllm && status=0 || status=$?
check "a dry run with a vllm chart candidate succeeds" 0 "$status"
[ "$status" -eq 0 ] || sed 's/^/    /' "${root}/run-vllm.log"
out="$(cat "${root}/run-vllm.log")"
vtgz="${root}/out-vllm/kubemoot-vllm-0.1.0.tgz"
check "packages the vllm chart at the final version" "1|0.1.0|0.1.0" \
  "$([ -f "$vtgz" ] && echo 1 || echo 0)|$(in_tgz "$vtgz" kubemoot-vllm/Chart.yaml | sed -n 's/^version: //p')|$(in_tgz "$vtgz" kubemoot-vllm/Chart.yaml | sed -n 's/^appVersion: //p' | tr -d '"')"
check "plans signing the vllm chart" 1 "$(grep -c '^sign ghcr.test/kubemoot/charts/kubemoot-vllm@.*(dry run: not signed)$' <<<"$out")"
check "plans the operator chart as before" 1 "$(grep -c '^sign ghcr.test/kubemoot/charts/kubemoot-operator@.*(dry run: not signed)$' <<<"$out")"
check "plans its final tag with the others" 1 "$(grep -c '^Final tags:.*vllm-chart-v0.1.0' <<<"$out")"
check "names its own GitHub Release" 1 "$(grep -c '^vllm-chart-v0.1.0	kubemoot-vllm chart 0.1.0	notes-vllm.md$' "${root}/out-vllm/releases.tsv")"
check "the operator release is still named" 1 "$(grep -c '^operator-chart-v0.92.583	Kubemoot 0.92.583	notes.md$' "${root}/out-vllm/releases.tsv")"
check "its notes give the install command" 1 "$(grep -c 'helm install vllm-gpu oci://ghcr.test/kubemoot/charts/kubemoot-vllm --version 0.1.0' "${root}/out-vllm/notes-vllm.md")"
check "its notes list the chart's changes only" "1|0" \
  "$(grep -c '^- The kubemoot-vllm chart (' "${root}/out-vllm/notes-vllm.md")|$(grep -c 'later work' "${root}/out-vllm/notes-vllm.md" || true)"
# Highlights lead the operator notes and not the vllm chart's.
mkdir -p .github
printf '<!-- release: 0.92.583 -->\nA release of streaming.\n\n### New\n\n- Streaming tokens.\n' > .github/release-highlights.md
DRY_RUN=true RC_TAG=latest run_publish vllmhl && status=0 || status=$?
check "a dry run with a highlights file succeeds" 0 "$status"
check "the operator notes carry the highlights" 1 "$(grep -c '^A release of streaming\.$' "${root}/out-vllmhl/notes.md")"
check "the highlights come before the changes list" 1 "$(awk '/^- Streaming tokens\./{h=NR} /^## Changes since/{c=NR} END{print (h && c && h < c) ? 1 : 0}' "${root}/out-vllmhl/notes.md")"
check "the vllm chart notes carry no highlights" 0 "$(grep -c 'A release of streaming' "${root}/out-vllmhl/notes-vllm.md" || true)"
check "the highlights lead the operator notes" "A release of streaming." "$(head -n 1 "${root}/out-vllmhl/notes.md")"
check "the install command follows the highlights" 1 "$(awk '/^- Streaming tokens\./{h=NR} /^helm install kubemoot /{i=NR} END{print (h && i && h < i) ? 1 : 0}' "${root}/out-vllmhl/notes.md")"
# RL_HIGHLIGHTS_FILE, as the workflow sets it, names the file.
printf '<!-- release: 0.92.583 -->\nNamed by the workflow.\n' > "${root}/named-highlights.md"
RL_HIGHLIGHTS_FILE="${root}/named-highlights.md" DRY_RUN=true RC_TAG=latest run_publish namedhl && status=0 || status=$?
check "the file RL_HIGHLIGHTS_FILE names leads the notes" "0|Named by the workflow." "${status}|$(head -n 1 "${root}/out-namedhl/notes.md")"
# A file for another release, or with no marker, stops the run before anything is pushed.
printf '<!-- release: 0.1.0 -->\nStale.\n' > .github/release-highlights.md
: > "$LOG"
DRY_RUN=true RC_TAG=latest run_publish stalehl && status=0 || status=$?
check "a dry run with highlights of another release fails" "1|1" \
  "${status}|$(grep -c 'is for release 0.1.0, not 0.92.583' "${root}/run-stalehl.log")"
printf 'No marker.\n' > .github/release-highlights.md
DRY_RUN=false RC_TAG=latest run_publish nomarker && status=0 || status=$?
check "a real run with unmarked highlights fails before any push" "1|1|0" \
  "${status}|$(grep -c 'must open with <!-- release: 0.92.583 -->' "${root}/run-nomarker.log")|$(grep -cE '^(helm push|crane (copy|tag))|publish-release-' "$LOG" || true)"
rm -f .github/release-highlights.md
check "dry run creates no vllm tag" "" "$(git tag -l 'vllm-chart-v0.1.0')"
check "the vllm chart is stamped from its candidate's commit" "$vllm_commit" "$(git rev-list -n 1 vllm-chart-v0.1.0-rc.0)"
check "git keeps the vllm chart at 0.0.0" "version: 0.0.0" "$(grep '^version:' "${vllm_chart_dir:-vllm/charts/kubemoot-vllm}/Chart.yaml")"

# A candidate whose final is already published is not published again.
git tag -a vllm-chart-v0.1.0 -m final "$vllm_commit"
DRY_RUN=true RC_TAG=latest run_publish vllmdone && status=0 || status=$?
check "a published vllm chart is skipped" "0|0" \
  "${status}|$(find "${root}/out-vllmdone" -name 'kubemoot-vllm-*' | wc -l | tr -d ' ')"
git tag -d vllm-chart-v0.1.0 >/dev/null

# Provenance: the vllm chart's goes to its own release, everything else to the operator's.
printf 'ghcr.test/kubemoot/agent-runtime\tsha256:aaa\nghcr.test/kubemoot/charts/kubemoot-operator\tsha256:bbb\nghcr.test/kubemoot/charts/kubemoot-vllm\tsha256:ccc\n' \
  > "${root}/subjects.tsv"
mkdir -p "${root}/prov"
cp "${root}/subjects.tsv" "${root}/prov/subjects.tsv"
# shellcheck disable=SC2016 # expanded by the inner bash
REGISTRY=harbor.test RELEASE_REGISTRY=ghcr.test OUT_DIR="${root}/prov" \
  bash -c 'source "$1"; write_provenance_map operator-chart-v1.0.0 kubemoot_1.0.0.intoto.jsonl vllm-chart-v0.1.0 kubemoot-vllm_0.1.0.intoto.jsonl' _ "${here}/publish-release.sh" > /dev/null 2>&1
check "splits the provenance between the two releases" \
  "operator-chart-v1.0.0|kubemoot_1.0.0.intoto.jsonl|ghcr.test/kubemoot/agent-runtime|sha256:aaa;operator-chart-v1.0.0|kubemoot_1.0.0.intoto.jsonl|ghcr.test/kubemoot/charts/kubemoot-operator|sha256:bbb;vllm-chart-v0.1.0|kubemoot-vllm_0.1.0.intoto.jsonl|ghcr.test/kubemoot/charts/kubemoot-vllm|sha256:ccc" \
  "$(tr '\t' '|' < "${root}/prov/provenance.tsv" | paste -sd';')"
# shellcheck disable=SC2016 # expanded by the inner bash
REGISTRY=harbor.test RELEASE_REGISTRY=ghcr.test OUT_DIR="${root}/prov" \
  bash -c 'source "$1"; write_provenance_map operator-chart-v1.0.0 kubemoot_1.0.0.intoto.jsonl' _ "${here}/publish-release.sh" > /dev/null 2>&1
check "without a vllm release everything goes to the operator's" 3 \
  "$(grep -c '^operator-chart-v1.0.0	kubemoot_1.0.0.intoto.jsonl	' "${root}/prov/provenance.tsv")"

# 11. This repository: versions live only in tags.
cd "$repo_root"
# The written highlights: valid for the version their marker names, and named by the workflow.
highlights_version="$(sed -nE '1s/^<!-- release: ([0-9]+\.[0-9]+\.[0-9]+) -->$/\1/p' .github/release-highlights.md)"
check "the highlights file names the version it is for" 1 "$([ -n "$highlights_version" ] && echo 1 || echo 0)"
# shellcheck disable=SC2016 # expanded by the inner bash
check "the highlights file passes rl_highlights" 1 \
  "$(bash -c 'source "$1"; text="$(rl_highlights .github/release-highlights.md "$2")" && [ -n "$text" ] && echo 1' _ "$RELEASE_LIB" "${highlights_version:-none}")"
check "publish-release.yaml names the highlights file" 1 \
  "$(grep -c '^ *RL_HIGHLIGHTS_FILE: \.github/release-highlights\.md$' .github/workflows/publish-release.yaml)"
for f in $(git ls-files '*Chart.yaml' ':!:architecture/fixtures/**'); do  # fixtures break the rule on purpose
  check "${f} holds version 0.0.0" "0.0.0|0.0.0" \
    "$(sed -nE 's/^version: *"?([^"]*)"?$/\1/p' "$f")|$(sed -nE 's/^appVersion: *"?([^"]*)"?$/\1/p' "$f")"
done
images="$(sed -nE 's#^[[:space:]]*IMAGE_NAME: kubemoot/([a-z0-9-]+)$#\1#p' .github/workflows/*.yaml | sort -u | paste -sd'|')"
check "knows the Kubemoot images" 1 "$([ -n "$images" ] && grep -q 'agent-runtime' <<<"$images" && echo 1 || echo 0)"
for f in $(git ls-files '*values.yaml' | grep -E '^(operator/chart|dashboard/charts)/'); do
  typed="$(grep -nE "(^|[\"' /])(${images}):[A-Za-z0-9._-]+" "$f" | grep -vE ":(${images}):0\.0\.0([\"' ]|$)|/(${images}):0\.0\.0([\"' ]|$)| (${images}):0\.0\.0([\"' ]|$)" || true)"
  check "${f} types no Kubemoot image version" "" "$typed"
done
# A script that sets pipefail must not pipe a secret into a login: a login that exits
# before reading it would fail the script with a broken pipe (a here-string cannot).
piped="$(grep -lE '^set -[a-z]*o pipefail|^set -euo pipefail' .github/scripts/*.sh \
  | grep -v 'test-publish-release\.sh$' | xargs -r grep -nE '\|[^|].*--password-stdin' | grep -vE '^[^:]+:[0-9]+:[[:space:]]*#' || true)"
check "no pipefail script pipes a secret into a login" "" "$piped"
# No workflow or script commits: generated code is committed by the developer and checked
# by ci.yaml, and a docs change reaches kubemoot-docs as a dispatch event.
commits="$(grep -nE 'git commit|git push.*(origin main|HEAD:main)|\[skip ci\]' .github/workflows/*.yaml .github/scripts/*.sh \
  | grep -vE '^[^:]+:[0-9]+:[[:space:]]*(#|echo )' | cut -d: -f1 | sort -u \
  | grep -vxE '\.github/scripts/test-(publish-release|export-quickstart-candidate|check-generated-files)\.sh' || true)"
check "no workflow or script commits to main" "" "$commits"
# kubemoot-docs' Release Docs Site listens for exactly this event type; a dispatch with
# no listener succeeds and builds nothing.
check "a docs change dispatches kubemoot-docs-changed" "1" \
  "$(grep -cE '^[[:space:]]+event-type: kubemoot-docs-changed$' .github/workflows/trigger-docs-rebuild.yaml)"
# The release workflows of the crews, kmoot and CrewForge listen for exactly this event and
# build new candidates with the finals just published. The dispatch job runs
# dispatch-clients.sh, whose target list is the three repositories; a dry run passes the
# input on and never holds the token.
check "the dispatch script sends kubemoot-published" "1" \
  "$(grep -cE '^EVENT_TYPE="kubemoot-published"$' .github/scripts/dispatch-clients.sh)"
check "the dispatch targets are the crews, kmoot and CrewForge" "1" \
  "$(grep -cE '^\[ "\$\{#repos\[@\]\}" -gt 0 \] \|\| repos=\(crews kmoot vscode-crewforge\)$' .github/scripts/dispatch-clients.sh)"
dispatch_job="$(awk '$0 == "  dispatch:" {on=1; print; next} on && /^  [a-z][a-z0-9-]*:/ {exit} on' .github/workflows/publish-release.yaml)"
check "the dispatch job runs dispatch-clients.sh" "1" "$(grep -cE 'bash \.github/scripts/dispatch-clients\.sh' <<<"$dispatch_job")"
check "the dispatch job passes the dry-run input" "1" \
  "$(grep -cE '^[[:space:]]+DRY_RUN: \$\{\{ inputs\.dry_run \}\}$' <<<"$dispatch_job")"
# shellcheck disable=SC2016 # the patterns are literal workflow text
check "the dispatch token is minted only outside a dry run, for the three clients" "1|1|1" \
  "$(grep -cF 'if: ${{ !inputs.dry_run }}' <<<"$dispatch_job")|$(grep -cF 'repositories: crews,kmoot,vscode-crewforge' <<<"$dispatch_job")|$(grep -cF 'GH_TOKEN: ${{ steps.app-token.outputs.token }}' <<<"$dispatch_job")"
check "no workflow dispatches kubemoot-published by other means" "0" \
  "$(grep -cE 'event-type: kubemoot-published|repository-dispatch' .github/workflows/publish-release.yaml || true)"
# Publishing takes the candidate the quickstart passed, and needs that pass.
check "publish releases the candidate the quickstart tested" "1|1" \
  "$(grep -cE '^[[:space:]]+needs: \[candidate, quickstart-candidate, quickstart-candidate-arm64\]$' .github/workflows/publish-release.yaml)|$(grep -cE 'RC_TAG: \$\{\{ needs\.candidate\.outputs\.rc_tag \}\}' .github/workflows/publish-release.yaml)"
# The quickstart gate: the shape of the jobs, not only their presence.
job_block() { awk -v j="  $1:" '$0 == j {on=1; print; next} on && /^  [a-z][a-z0-9-]*:/ {exit} on' .github/workflows/publish-release.yaml; }
check "the candidate job runs on the homelab runner, from main only, and not when resuming" "1|1" \
  "$(job_block candidate | grep -cE "^    if: github.ref == 'refs/heads/main' && inputs.resume_run == ''$")|$(grep -cE '^    runs-on: homelab-runners$' .github/workflows/export-candidate.yaml)"
# The export is the shared export-candidate.yaml: the candidate job calls it (its runner is the called job's).
check "the candidate job calls the shared export, with the Staging requirement" "1|1" \
  "$(job_block candidate | grep -cE '^    uses: ./.github/workflows/export-candidate.yaml$')|$(job_block candidate | grep -cE '^      require_staging: true$')"
check "the shared export touches no GHCR or release-registry credential" "0" \
  "$(grep -c 'GHCR\|RELEASE_REGISTRY' .github/workflows/export-candidate.yaml)"
check "the candidate job runs in a dry run too" "0" "$(job_block candidate | grep -c 'dry_run')"
check "quickstart-candidate follows the candidate and runs in a dry run too" "1|0" \
  "$(job_block quickstart-candidate | grep -cE '^    needs: candidate$')|$(job_block quickstart-candidate | grep -c 'dry_run')"
# shellcheck disable=SC2016  # the pattern is literal workflow text
check "quickstart-candidate hands the quickstart the candidate and no secrets" "1|0|0" \
  "$(job_block quickstart-candidate | grep -c 'candidate_tag: \${{ needs.candidate.outputs.rc_tag }}')|$(job_block quickstart-candidate | grep -c 'secrets')|$(job_block quickstart-candidate | grep -c 'GHCR')"
# GHCR is written with the workflow's own token, never a stored one.
check "no workflow reads a GHCR secret" "" "$(grep -n 'secrets.GHCR' .github/workflows/*.yaml || true)"
check "the jobs that push to GHCR hold packages: write, the rest do not" "1|1|0" \
  "$(job_block publish | grep -c 'packages: write')|$(job_block attest | grep -c 'packages: write')|$(job_block release | grep -c 'packages')"
check "publish runs from main after the quickstart on the candidate" "1|1" \
  "$(job_block publish | grep -cE "^    if: github.ref == 'refs/heads/main'$")|$(job_block publish | grep -cE '^    needs: \[candidate, quickstart-candidate, quickstart-candidate-arm64\]$')"
# The arm64 install of the same candidate gates publishing like the amd64 one.
check "the arm64 export pulls the arm64 platform of the same candidate" "1|1|1" \
  "$(job_block candidate-arm64 | grep -cE '^    uses: ./.github/workflows/export-candidate.yaml$')|$(job_block candidate-arm64 | grep -cE '^      platform: linux/arm64$')|$(job_block candidate-arm64 | grep -cE '^      rc_tag: \$\{\{ needs\.candidate\.outputs\.rc_tag \}\}$')"
check "the arm64 quickstart runs the arm64 export on the hosted arm64 runner" "1|1" \
  "$(job_block quickstart-candidate-arm64 | grep -cE '^      candidate_artifact: quickstart-candidate-arm64$')|$(job_block quickstart-candidate-arm64 | grep -cE '^      runner: ubuntu-24.04-arm$')"
check "the arm64 rehearsal runs on the hosted arm64 runner, in a dry run only" "1|1" \
  "$(job_block quickstart-rehearsal-arm64 | grep -cE '^      runner: ubuntu-24.04-arm$')|$(job_block quickstart-rehearsal-arm64 | grep -cE '^    if: \$\{\{ inputs.dry_run \}\}$')"
check "the dry-run status requires the arm64 jobs" "1" \
  "$(job_block dry-run-status | grep -c 'required: .*quickstart-candidate-arm64 .*quickstart-rehearsal-arm64')"
check "the post-publish quickstart still runs after publish, not in a dry run" "1|1" \
  "$(job_block quickstart | grep -cE '^    needs: publish$')|$(job_block quickstart | grep -cE '^    if: \$\{\{ !inputs.dry_run \}\}$')"
check "the GitHub Release still waits for the post-publish quickstart (or a resume that checked it)" "1|1|1" \
  "$(job_block release | grep -cE '^    needs: \[candidate, publish, attest, quickstart, resume, sign-installer\]$')|$(job_block release | grep -c "needs.quickstart.result == 'success'")|$(job_block release | grep -c "needs.resume.result == 'success'")"
check "only the sign-installer job of the release holds id-token: write, the release job holds none" "1|0" \
  "$(job_block sign-installer | grep -c 'id-token: write')|$(job_block release | grep -c 'id-token')"
check "the release status job reports and never fails the release" "1|1|1" \
  "$(job_block release-status | grep -cE '^    needs: \[publish, resume, dispatch\]$')|$(job_block release-status | grep -c 'Release status check failed')|$(job_block release-status | grep -c 'Unpublished breaking changes')"
check "the exported candidate is kept one day and overwritten" "1|1" \
  "$(grep -c 'retention-days: 1$' .github/workflows/export-candidate.yaml)|$(grep -c 'overwrite: true' .github/workflows/export-candidate.yaml)"
# shellcheck disable=SC2016  # the patterns are literal workflow text
check "quickstart.yaml: the candidate load and the published-image pull each follow the plan, and the only unconditional continue-on-error is the tally's download" "1|1|1" \
  "$(grep -c "if: needs.plan.outputs.candidate == 'true'" .github/workflows/quickstart.yaml)|$(grep -c "if: needs.plan.outputs.candidate != 'true'" .github/workflows/quickstart.yaml)|$(grep -c 'continue-on-error: true' .github/workflows/quickstart.yaml)"
check "quickstart.yaml: a release's quickstart job keeps its name, which resume-release.sh matches" "1" \
  "$(grep -cF "name: \${{ needs.plan.outputs.measure == 'true' && format('quickstart {0}', matrix.copy) || 'quickstart' }}" .github/workflows/quickstart.yaml)"
check "publish-release.yaml: both quickstart calls grant the actions: read the called workflow asks for" "1|1" \
  "$(job_block quickstart-candidate | grep -c 'actions: read')|$(job_block quickstart | grep -c 'actions: read')"
# Publish Release calls the workflow twice in one run; an artifact name may be used once per run.
check "quickstart.yaml: every artifact it uploads is named for its call" "0" \
  "$(grep -A3 'upload-artifact@' .github/workflows/quickstart.yaml | grep -E '^\s+name: ' | grep -vc 'env.VERDICT_KEY' || true)"
check "quickstart.yaml: only a measurement lets the scaffolded-crew check fail" "1" \
  "$(grep -c "continue-on-error: \${{ needs.plan.outputs.measure == 'true' }}" .github/workflows/quickstart.yaml)"
check "no workflow passes every secret to a called workflow" "" "$(grep -n 'secrets: inherit' .github/workflows/publish-release.yaml .github/workflows/quickstart.yaml || true)"
check "the release workflows use one pin for the artifact actions and the release helpers" "1|1|1" \
  "$(grep -ohE 'actions/upload-artifact@[0-9a-f]{40}' .github/workflows/publish-release.yaml | sort -u | wc -l | tr -d ' ')|$(grep -ohE 'actions/download-artifact@[0-9a-f]{40}' .github/workflows/publish-release.yaml .github/workflows/quickstart.yaml | sort -u | wc -l | tr -d ' ')|$(grep -ohE 'release-actions/setup@[0-9a-f]{40}' .github/workflows/publish-release.yaml | sort -u | wc -l | tr -d ' ')"
check "no workflow writes a chart file" "" \
  "$(grep -nE '(sed|yq).*(Chart|values)\.yaml' .github/workflows/*.yaml | grep -v 'integration-test' || true)"

# The workspace-access series continues the artifact-access one. The version action takes the last
# FINAL <prefix>X.Y.Z tag as its base and ignores candidate tags, so the series is seeded with a final
# tag (the last artifact-access final, 0.348.0 when this was written) on the commit before the rename.
# A candidate-only seed would be no base at all, and the series would restart at 0.1.0.
# shellcheck source=/dev/null
source "$RELEASE_LIB"
seed_repo="${root}/seed"
git init -q "$seed_repo"
(
  cd "$seed_repo"
  git -c user.name=t -c user.email=t@t commit -q --allow-empty -m "before the rename"
  git tag workspace-access-v0.349.0-rc.0
)
check "a candidate-only seed is no base: the series would restart" "" \
  "$(cd "$seed_repo" && rl_latest_final workspace-access-v HEAD)"
(cd "$seed_repo" && git tag workspace-access-v0.348.0)
check "a final seed is the base of the series" "workspace-access-v0.348.0" \
  "$(cd "$seed_repo" && rl_latest_final workspace-access-v HEAD)"
check "a breaking commit on the seeded series goes to the next minor, not 1.0.0" "0.349.0-rc.3" \
  "$(cd "$seed_repo" && rl_held_version workspace-access-v 1.0.0-rc.3 false)"
check "the first candidate after the seed is rc.N of the next minor" "0.349.0-rc.7" \
  "$(cd "$seed_repo" && git -c user.name=t -c user.email=t@t commit -q --allow-empty -m "feat!: rename" && rl_free_rc workspace-access-v 0.349.0-rc.7 false)"
check "the release workflow builds on the workspace-access tag series" "1" \
  "$(grep -c 'tag_prefix: "workspace-access-v"' .github/workflows/release-workspace-access.yaml)"
check "the release workflow allows no major bump" "0" \
  "$(grep -c 'allow_major: .true.' .github/workflows/release-workspace-access.yaml || true)"

if [ "$failures" -ne 0 ]; then echo "${failures} test(s) failed"; exit 1; fi
echo "all release script tests passed"
