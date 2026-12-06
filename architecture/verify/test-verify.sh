#!/usr/bin/env bash
# Tests of the checks themselves: the ADL linter, the traceability check and the two pull request
# gates must reject what they are meant to reject and accept a recorded decision.
# Usage: verify/test-verify.sh    exit 0 = every case behaved
set -uo pipefail
arch="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
repo="$(cd "${arch}/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
failures=0 n=0

expect() { # name, want (pass|fail), command...
  local name="$1" want="$2"
  shift 2
  n=$((n + 1))
  if "$@" >"${work}/log" 2>&1; then got=pass; else got=fail; fi
  if [ "${got}" = "${want}" ]; then echo "ok   ${name}"; else
    echo "FAIL ${name}: wanted ${want}, got ${got}" >&2; sed 's/^/       /' "${work}/log" >&2; failures=$((failures + 1)); fi
}

# --- the linter ---
adl() { # dir, content: one component with the given body
  mkdir -p "$1"; printf '%s\n' "$2" >"$1/t.adl"
}
head_lines='DEFINE COMPONENT t
DESCRIPTION a test component
PATHS scripts'
expect "lint accepts the real ADL" pass bash "${arch}/verify/lint-adl.sh"
adl "${work}/ok" "${head_lines}
ASSERT [one] a rule
WHEN [two] a state THEN an action
NEVER [three] a thing
CHECKED IN kmctl"
expect "lint accepts every keyword" pass bash "${arch}/verify/lint-adl.sh" "${work}/ok" "${repo}"
adl "${work}/dup" "${head_lines}
ASSERT [one] a rule
NEVER [one] another rule"
expect "lint rejects a duplicate id" fail bash "${arch}/verify/lint-adl.sh" "${work}/dup" "${repo}"
adl "${work}/nopaths" "DEFINE COMPONENT t
DESCRIPTION a test component
ASSERT [one] a rule"
expect "lint rejects a rule without PATHS" fail bash "${arch}/verify/lint-adl.sh" "${work}/nopaths" "${repo}"
adl "${work}/gone" "DEFINE COMPONENT t
DESCRIPTION a test component
PATHS does/not/exist
ASSERT [one] a rule"
expect "lint rejects a component that does not exist" fail bash "${arch}/verify/lint-adl.sh" "${work}/gone" "${repo}"
adl "${work}/dash" "${head_lines}
ASSERT [one] a rule $(printf '\342\200\224') with a dash"
expect "lint rejects an em dash" fail bash "${arch}/verify/lint-adl.sh" "${work}/dash" "${repo}"
adl "${work}/nothen" "${head_lines}
WHEN [one] a state and no action"
expect "lint rejects WHEN without THEN" fail bash "${arch}/verify/lint-adl.sh" "${work}/nothen" "${repo}"
adl "${work}/repo" "${head_lines}
ASSERT [one] a rule
CHECKED IN nowhere"
adl "${work}/runs" "${head_lines}
ASSERT [one] a runtime rule
RUNS IN integration-test"
expect "lint accepts RUNS IN a known stage" pass bash "${arch}/verify/lint-adl.sh" "${work}/runs" "${repo}"
adl "${work}/stage" "${head_lines}
ASSERT [one] a runtime rule
RUNS IN nowhere"
expect "lint rejects RUNS IN an unknown stage" fail bash "${arch}/verify/lint-adl.sh" "${work}/stage" "${repo}"
adl "${work}/orphanruns" "${head_lines}
ASSERT [one] a rule
DESCRIPTION stray
RUNS IN integration-test"
expect "lint rejects RUNS IN that follows no rule" fail bash "${arch}/verify/lint-adl.sh" "${work}/orphanruns" "${repo}"
expect "lint rejects an unknown repository" fail bash "${arch}/verify/lint-adl.sh" "${work}/repo" "${repo}"
adl "${work}/badid" "${head_lines}
ASSERT [Bad_Id] a rule"
expect "lint rejects a malformed id" fail bash "${arch}/verify/lint-adl.sh" "${work}/badid" "${repo}"
adl "${work}/noid" "${head_lines}
ASSERT a rule with no id"
expect "lint rejects a rule without an id" fail bash "${arch}/verify/lint-adl.sh" "${work}/noid" "${repo}"
adl "${work}/norule" "${head_lines}"
expect "lint rejects a component with no rule" fail bash "${arch}/verify/lint-adl.sh" "${work}/norule" "${repo}"
adl "${work}/junk" "${head_lines}
ASSERT [one] a rule
this is prose"
expect "lint rejects an unknown statement" fail bash "${arch}/verify/lint-adl.sh" "${work}/junk" "${repo}"

# --- traceability, on a copy of this directory ---
copy() { rm -rf "${work}/arch"; mkdir "${work}/arch"; cp -r "${arch}/adl" "${arch}/fitness" "${arch}/fixtures" "${arch}/healthy" "${work}/arch/"; }
copy
expect "traceability accepts the real tree" pass bash "${arch}/verify/traceability.sh"
rm "${work}/arch/fitness/names-no-homelab.sh"
expect "traceability rejects a rule with no function" fail bash "${arch}/verify/traceability.sh" "${work}/arch"
copy; sed -i 's/^# Rule: .*/# Rule: no-such-rule/' "${work}/arch/fitness/names-no-homelab.sh"
expect "traceability rejects a function naming no rule" fail bash "${arch}/verify/traceability.sh" "${work}/arch"
copy; sed -i 's/^# ADL: .*/# ADL: NEVER [names-no-homelab] something softer/' "${work}/arch/fitness/names-no-homelab.sh"
expect "traceability rejects a stale quote of the ADL" fail bash "${arch}/verify/traceability.sh" "${work}/arch"
copy; rm -r "${work}/arch/fixtures/names-no-homelab"
expect "traceability rejects a rule with no violation fixture" fail bash "${arch}/verify/traceability.sh" "${work}/arch"
copy; cp "${work}/arch/fitness/names-no-homelab.sh" "${work}/arch/fitness/extra.sh"
expect "traceability rejects a function that is not named for its rule" fail bash "${arch}/verify/traceability.sh" "${work}/arch"
copy; mkdir -p "${work}/arch/fixtures/orphan/c"
expect "traceability rejects a fixture of no rule" fail bash "${arch}/verify/traceability.sh" "${work}/arch"

copy; rm -r "${work}/arch/healthy/moot-healthy-after-deploy"
expect "traceability rejects a runtime rule with no healthy recording" fail bash "${arch}/verify/traceability.sh" "${work}/arch"
copy; rm -r "${work}/arch/healthy/embeddings-follow-model"
expect "traceability rejects the other runtime rule with no healthy recording" fail bash "${arch}/verify/traceability.sh" "${work}/arch"
copy; : >"${work}/arch/healthy/embeddings-follow-model/ragsources.json"
expect "traceability rejects a runtime rule with one of its two named recordings empty" fail bash "${arch}/verify/traceability.sh" "${work}/arch"
copy; rm "${work}/arch/healthy/embeddings-follow-model/embeddingmodels.json"
expect "traceability rejects a runtime rule with only one of its two named recordings" fail bash "${arch}/verify/traceability.sh" "${work}/arch"
copy; rm "${work}/arch/healthy/moot-healthy-after-deploy/moots.json"
expect "traceability still requires moots.json of the Moot rule" fail bash "${arch}/verify/traceability.sh" "${work}/arch"
copy; sed -i '/^# Recordings:/d' "${work}/arch/fitness/embeddings-follow-model.sh"
expect "traceability rejects a runtime function that names no recordings" fail bash "${arch}/verify/traceability.sh" "${work}/arch"
copy; mv "${work}/arch/healthy/embeddings-follow-model/embeddingmodels.json" "${work}/arch/healthy/embeddings-follow-model/other.json"
expect "traceability rejects a recording under another name than the function names" fail bash "${arch}/verify/traceability.sh" "${work}/arch"
copy; sed -i '/^# Tier: runtime/d' "${work}/arch/fitness/moot-healthy-after-deploy.sh"
expect "traceability rejects a runtime rule whose function is not marked runtime" fail bash "${arch}/verify/traceability.sh" "${work}/arch"

# --- the runtime function: passes the healthy recording, fails each way a Moot can be unhealthy ---
runtime_fn="${arch}/fitness/moot-healthy-after-deploy.sh"
rec="${arch}/healthy/moot-healthy-after-deploy"
expect "runtime function passes the healthy recording" pass bash "${runtime_fn}" "${rec}"
expect "runtime function fails a directory that is not there" fail bash "${runtime_fn}" "${work}/absent"
mutate() { # name, file, jq filter: a copy of the healthy recording with one change
  rm -rf "${work}/rec"; cp -r "${rec}" "${work}/rec"; jq "$3" "${rec}/$2.json" >"${work}/rec/$2.json"
}
mutate bus moots '(.items[0].status.conditions[]|select(.type=="Bus")).status="False"'
expect "runtime function fails Bus False" fail bash "${runtime_fn}" "${work}/rec"
mutate ready moots '.items[0].status.conditions|=map(select(.type!="Ready"))'
expect "runtime function fails a missing Ready condition" fail bash "${runtime_fn}" "${work}/rec"
mutate unavailable deployments '.items[0].status.readyReplicas=0'
expect "runtime function fails an unavailable store Deployment" fail bash "${runtime_fn}" "${work}/rec"
mutate noendpoint endpointslices '.items[0].endpoints[0].conditions.ready=false'
expect "runtime function fails a store with no ready endpoint" fail bash "${runtime_fn}" "${work}/rec"
mutate noreadyfield endpointslices '.items[0].endpoints[0].conditions|=del(.ready)'
expect "runtime function reads an endpoint with no ready field as ready" pass bash "${runtime_fn}" "${work}/rec"
mutate otherdeploy deployments '.items[0].metadata.name="other"'
expect "runtime function fails when the Deployment is not named moot-store" fail bash "${runtime_fn}" "${work}/rec"
rm -rf "${work}/rec"; cp -r "${rec}" "${work}/rec"; printf 'not json' >"${work}/rec/moots.json"
expect "runtime function fails unreadable recordings" fail bash "${runtime_fn}" "${work}/rec"

# --- embeddings-follow-model, the live half: passes the healthy recording, fails each way an index can lag its model ---
emb_fn="${arch}/fitness/embeddings-follow-model.sh"
emb="${arch}/healthy/embeddings-follow-model"
expect "embeddings function passes the healthy recording" pass bash "${emb_fn}" "${emb}"
embmutate() { # file, jq filter: a copy of the healthy recording with one change
  rm -rf "${work}/emb"; cp -r "${emb}" "${work}/emb"; jq "$2" "${emb}/$1.json" >"${work}/emb/$1.json"
}
embmutate embeddingmodels '.items[0].status.fingerprint.probeSet="v2"|.items[0].status.fingerprint.id="other"'
expect "embeddings function does not compare fingerprints of different probe sets" pass bash "${emb_fn}" "${work}/emb"
embmutate embeddingmodels '.items[0].status.identity.digest=""'
expect "embeddings function reads a part the model does not report as no difference" pass bash "${emb_fn}" "${work}/emb"
embmutate embeddingmodels '.items[0].metadata.name="another"'
expect "embeddings function skips a RAGSource whose model is not there" pass bash "${emb_fn}" "${work}/emb"
embmutate embeddingmodels '.items[0].status.fingerprint.id="fp-new"'
expect "embeddings function fails a fingerprint that moved" fail bash "${emb_fn}" "${work}/emb"
embmutate ragsources '.items[1].status.building=null'
expect "embeddings function fails an old index with no rebuild beside it" fail bash "${emb_fn}" "${work}/emb"
rm -rf "${work}/emb"; cp -r "${emb}" "${work}/emb"; printf 'not json' >"${work}/emb/ragsources.json"
expect "embeddings function fails unreadable recordings" fail bash "${emb_fn}" "${work}/emb"
rm -rf "${work}/emb"; cp -r "${emb}" "${work}/emb"; rm "${work}/emb/embeddingmodels.json"
expect "embeddings function fails a recording with a file missing" fail bash "${emb_fn}" "${work}/emb"

# --- model-call-only-ready-servers passes a tree whose every ranking is limited to ready models ---
tree="${work}/ready-tree"
mkdir -p "${tree}/agent-runtime/src/main/java/ai/kubemoot/agent/chat" "${tree}/agent-runtime/src/main/java/ai/kubemoot/agent/modelserver"
cat > "${tree}/agent-runtime/src/main/java/ai/kubemoot/agent/chat/ChatService.java" <<'JAVA'
public class ChatService {
    private Ranking mullingRanking(List<ServerState> states) {
        return rankPhase(bound(states), states,
                candidatePolicy == null ? null : candidatePolicy::mullingRanking);
    }
    private Ranking triageRanking(String bound, List<ServerState> states) {
        return rankPhase(bound, states, candidatePolicy == null ? null : candidatePolicy::triageRanking);
    }
    private Ranking rankPhase(String bound, List<ServerState> states, PhaseRanker phase) {
        if (states.isEmpty()) {
            return new Ranking(bound, List.of());
        }
        return phase.rank(bound, speed, ctx)
                .onlyAvailable(m -> ready(states, m), bound);
    }
}
JAVA
cat > "${tree}/agent-runtime/src/main/java/ai/kubemoot/agent/modelserver/ModelCandidates.java" <<'JAVA'
public final class ModelCandidates {
    Ranking rank(Scoring scoring) {
        Ranking base = guard(scoring).onlyAvailable(scoring.available(), bound);
        return base;
    }
    private static List<Candidate> tierOf(List<Candidate> ranked, Scoring scoring) {
        return bestTier(available);
    }
}
JAVA
mkdir -p "${tree}/placement-core/src/main/java/ai/kubemoot/agent/modelserver"
cat > "${tree}/placement-core/src/main/java/ai/kubemoot/agent/modelserver/PlacementFeasibility.java" <<'JAVA'
public final class PlacementFeasibility {
    public static Optional<Refusal> refusal(List<ServerState> states) {
        if (states == null || states.isEmpty()) {
            return Optional.empty();
        }
        return Optional.empty();
    }
}
JAVA
expect "model-call-only-ready-servers passes a tree whose rankings are limited" pass bash "${arch}/fitness/model-call-only-ready-servers.sh" "${tree}"
sed -i 's/candidatePolicy::triageRanking)/candidatePolicy.triageRanking(bound, speed, ctx))/; s/return rankPhase(bound, states, candidatePolicy == null ? null : /return (/' "${tree}/agent-runtime/src/main/java/ai/kubemoot/agent/chat/ChatService.java"
expect "model-call-only-ready-servers rejects a ranking taken outside rankPhase" fail bash "${arch}/fitness/model-call-only-ready-servers.sh" "${tree}"

# --- the fixtures runner rejects a function that passes its own violation ---
copy; printf '#!/usr/bin/env bash\n# Rule: names-no-homelab\n# ADL: x\necho PASS\nexit 0\n' >"${work}/arch/fitness/names-no-homelab.sh"
mkdir -p "${work}/arch/verify"; cp "${arch}/verify/run-fixtures.sh" "${work}/arch/verify/"
find "${work}/arch/fixtures" -mindepth 1 -maxdepth 1 ! -name names-no-homelab -exec rm -rf {} +
expect "fixtures reject a function that passes its violation" fail bash "${work}/arch/verify/run-fixtures.sh" "${work}/arch"

# --- the pull request gates accept a recorded decision ---
build() { # fixture-setup-path, dest
  mkdir -p "$2"; bash "$1" "$2" >/dev/null 2>&1
}
amend() { # dest, message
  (cd "$1" && git -c user.name=t -c user.email=t@example.invalid commit -q --amend -m "$2")
}
gate() { # rule, dest
  ARCH_BASE="$(cat "$2/.arch-base")" bash "${arch}/fitness/$1.sh" "$2"
}
s="${arch}/fixtures/surface-no-silent-removal/route-removed-without-decision/setup.sh"
for msg in "feat!: remove the b route" "refactor: tidy

BREAKING CHANGE: the b route is gone" "refactor: tidy

Removes: the b route"; do
  build "${s}" "${work}/s"; amend "${work}/s" "${msg}"
  expect "surface gate accepts '${msg%%$'\n'*}' with its marker" pass gate surface-no-silent-removal "${work}/s"
  rm -rf "${work}/s"
done
t="${arch}/fixtures/tests-no-silent-removal/removed-cases-from-a-file/setup.sh"
for msg in "feat!: drop the cases" "fix: tidy

Removes: the dropped cases" "fix: drop TestDropped and the 'exports the memory' case"; do
  build "${t}" "${work}/t"; amend "${work}/t" "${msg}"
  expect "tests gate accepts '${msg%%$'\n'*}'" pass gate tests-no-silent-removal "${work}/t"
  rm -rf "${work}/t"
done
build "${t}" "${work}/t"; amend "${work}/t" "fix: drop TestDropped only"
expect "tests gate rejects a message that names only one of two removals" fail gate tests-no-silent-removal "${work}/t"
rm -rf "${work}/t"
build "${arch}/fixtures/tests-no-silent-removal/deleted-test-file/setup.sh" "${work}/t"
amend "${work}/t" "refactor: delete export_test.go

Removes: TestKeepsTheExport, folded into the contract suite"
expect "tests gate accepts a deleted file with a Removes line" pass gate tests-no-silent-removal "${work}/t"
rm -rf "${work}/t"
# a test moved to another file keeps its name, so it is not a removal
# shellcheck source=../fixtures/git-helper.sh
source "${arch}/fixtures/git-helper.sh"
mkdir -p "${work}/m"
(
  git_init "${work}/m"; mkdir pkg
  printf 'package pkg\n\nimport "testing"\n\nfunc TestMoves(t *testing.T) {}\n' >pkg/a_test.go
  git_commit "chore: base"; git rev-parse HEAD >.arch-base
  git mv pkg/a_test.go pkg/b_test.go; git_commit "refactor: rename the file"
) >/dev/null 2>&1
expect "tests gate accepts a moved test" pass gate tests-no-silent-removal "${work}/m"
(
  git_init "${work}/j"; mkdir -p src
  printf 'class ATest {\n  @Test\n  void keeps() {}\n  private void helper() {}\n}\n' >src/ATest.java
  git_commit "chore: base"; git rev-parse HEAD >.arch-base
  printf 'class ATest {\n  @Test\n  void keeps() {}\n}\n' >src/ATest.java; git_commit "refactor: drop a helper"
) >/dev/null 2>&1
expect "tests gate ignores a deleted Java helper" pass gate tests-no-silent-removal "${work}/j"
(
  git_init "${work}/k"; mkdir -p src
  printf 'class ATest {\n  @Test\n  void keeps() {}\n  @Test\n  void goes() {}\n}\n' >src/ATest.java
  git_commit "chore: base"; git rev-parse HEAD >.arch-base
  printf 'class ATest {\n  @Test\n  void keeps() {}\n}\n' >src/ATest.java; git_commit "refactor: tidy"
) >/dev/null 2>&1
expect "tests gate catches a deleted Java test" fail gate tests-no-silent-removal "${work}/k"

# --- the tool check: a missing tool stops the run, named, and never reads as a violation ---
tools_without() { # tool: a PATH holding every required tool but the one named
  rm -rf "${work:?}/bin"; mkdir -p "${work}/bin"
  for t in bash git grep awk sed find sort diff mktemp jq go helm yq make; do
    [ "$t" = "$1" ] && continue
    p="$(command -v "$t")" && ln -s "$p" "${work}/bin/$t"
  done
}
expect "the tool check passes with every tool present" pass bash "${arch}/verify/require-tools.sh"
tools_without helm
expect "the tool check fails when helm is missing" fail env PATH="${work}/bin" bash "${arch}/verify/require-tools.sh"
out="$(env PATH="${work}/bin" "$(command -v bash)" "${arch}/verify/require-tools.sh" 2>&1)"
if grep -q 'helm' <<<"${out}"; then echo "ok   the tool check names helm"; n=$((n + 1)); else
  echo "FAIL the tool check does not name the missing helm" >&2; failures=$((failures + 1)); n=$((n + 1)); fi
tools_without yq
expect "the tool check fails when yq is missing" fail env PATH="${work}/bin" bash "${arch}/verify/require-tools.sh"
(cd "${repo}" && true)

# --- the dependency helpers of fitness/lib/lib.sh ---
deptree="${work}/deps"
mkdir -p "${deptree}/a/gradle" "${deptree}/node_modules/x" "${deptree}/architecture/fixtures"
for f in a/go.mod a/go.sum a/build.gradle.kts a/settings.gradle.kts a/gradle/libs.versions.toml a/Pipfile a/setup.py a/requirements.txt \
  a/pyproject.toml a/package.json a/package-lock.json a/pom.xml; do printf 'x\n' >"${deptree}/${f}"; done
printf 'x\n' >"${deptree}/node_modules/x/package.json"
printf 'x\n' >"${deptree}/architecture/fixtures/go.mod"
deps() { (cd "${deptree}" && bash -c 'source "$1/fitness/lib/lib.sh"; arch_dep_files' _ "${arch}"); }
expect_deps_all() { [ "$(deps | wc -l)" -eq 12 ]; }
expect "arch_dep_files lists the manifests, catalog, settings, setup files and lockfiles, and skips node_modules and architecture" pass expect_deps_all
printf 'module m\n\nrequire github.com/redis/go-redis/v9 v9.5.1 // a comment\n' >"${deptree}/a/go.mod"
printf 'github.com/redis/go-redis/v9 v9.5.1 h1:redisredisredis=\n' >"${deptree}/a/go.sum"
printf '{"packages": {"x": {"integrity": "sha512-redis=="}}}\n' >"${deptree}/a/package-lock.json"
printf '# redis in a comment\n' >"${deptree}/a/Pipfile"
hits() { (cd "${deptree}" && bash -c 'source "$1/fitness/lib/lib.sh"; arch_init nats-is-the-bus "$2"; arch_dep_hits "$3" "${4:-}"' _ "${arch}" "${deptree}" "$@") 2>&1; }
hit_on_manifest() { hits redis | grep -q '^./a/go.mod:3:'; }
expect "arch_dep_hits finds a name in a manifest" pass hit_on_manifest
hit_on_sum() { hits redis | grep -q '^./a/go.sum:1:'; }
expect "arch_dep_hits finds a module name in go.sum" pass hit_on_sum
hash_ignored() { ! hits redis | grep -q 'package-lock.json'; }
expect "arch_dep_hits ignores an integrity hash" pass hash_ignored
comment_ignored() { ! hits redis | grep -q 'Pipfile'; }
expect "arch_dep_hits ignores a comment line" pass comment_ignored
exception_applied() { [ -z "$(hits redis '^\./a/')" ]; }
expect "arch_dep_hits drops what the exception matches" pass exception_applied
nothing_to_check() { (cd "${work}" && mkdir -p emptydeps && bash -c 'source "$1/fitness/lib/lib.sh"; arch_init nats-is-the-bus "$2"; arch_dep_hits x' _ "${arch}" "${work}/emptydeps") 2>&1 | grep -q 'nothing can be checked'; }
expect "arch_dep_hits fails a tree with no dependency file" pass nothing_to_check

# --- a clean tree passes: the dashboard rule must not take a Helm chart helper or the topology graph for a chart library ---
expect "dashboards-through-the-map passes a clean dashboard (crew-chart.js, cytoscape)" pass bash "${arch}/fitness/dashboards-through-the-map.sh" "${arch}/healthy/dashboards-through-the-map"

if [ "${failures}" -gt 0 ]; then echo "test-verify: ${failures} of ${n} cases failed" >&2; exit 1; fi
echo "test-verify: all ${n} cases behaved"
