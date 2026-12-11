#!/usr/bin/env bash
# Tests of the checks themselves: the ADL reader and linter, the traceability check, the right-reason fixture runner,
# the agreement check, the evidence readers of fitness/lib and the two pull request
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
mkdir -p "${work}/arch/verify"; cp "${arch}/verify/run-fixtures.sh" "${arch}/verify/fail-tags.sh" "${work}/arch/verify/"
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
clean_dashboards() { local t; for t in "${arch}"/healthy/dashboards-through-the-map/*/; do bash "${arch}/fitness/dashboards-through-the-map.sh" "${t%/}" >/dev/null || return 1; done; }
expect "dashboards-through-the-map passes a clean dashboard (crew-chart.js, cytoscape)" pass clean_dashboards


# --- the ADL reader: a statement continues on indented lines, a WHEN case names its id after THEN ---
mkdir -p "${work}/awk"
printf '%s\n' 'NEVER [r] a rule' '    on two lines' '# a reason' 'WHEN a state THEN [r/c] an action' '    stray' >"${work}/awk/t.adl"
printf '%s\n' '    an orphan' >"${work}/awk/u.adl"
statements() { awk -f "${arch}/fitness/lib/adl.awk" "${work}/awk/t.adl" "${work}/awk/u.adl"; }
joins_lines() { statements | awk -F'\t' '$2 == 1' | grep -qP '\tNEVER\tr\tNEVER \[r\] a rule on two lines$'; }
expect "the ADL reader joins an indented line to its statement" pass joins_lines
when_ref() { statements | awk -F'\t' '$2 == 4 { print $4 }' | grep -qx 'r/c'; }
expect "the ADL reader reads the case of WHEN <state> THEN [id/case]" pass when_ref
reason_ends() { statements | awk -F'\t' '$2 == 4' | grep -q 'an action stray$'; }
expect "the ADL reader joins a continuation after a WHEN case" pass reason_ends
orphan() { statements | awk -F'\t' '$3 == "ORPHAN"' | grep -q 'an orphan'; }
expect "the ADL reader reports an indented line that continues nothing" pass orphan

# --- a rule with cases, in a small architecture directory of its own ---
mini="${work}/mini"
mkmini() {
  rm -rf "${mini}"
  mkdir -p "${mini}/adl" "${mini}/fitness/lib" "${mini}/verify" "${mini}/healthy/demo/base" "${mini}/fixtures/demo"
  cp "${arch}"/fitness/lib/lib.sh "${arch}"/fitness/lib/sources.sh "${arch}"/fitness/lib/adl.awk "${mini}/fitness/lib/"
  cp "${arch}"/verify/*.sh "${mini}/verify/"
  printf '%s\n' 'DEFINE COMPONENT demo' 'DESCRIPTION a rule with cases' '# why the rule exists' \
    'DEFINE PLACE the scripts AS scripts .github/workflows' \
    'NEVER [demo] the code says' '    a forbidden word' \
    'NEVER [demo/forbidden-word] production code says forbidden, as a word,' '    on any line' \
    'ASSERT [demo/longer-word] the word inside a longer word, such as unforbiddenly, is allowed' >"${mini}/adl/t.adl"
  cat >"${mini}/fitness/demo.sh" <<'FN'
#!/usr/bin/env bash
# Rule: demo
# ADL: NEVER [demo] the code says a forbidden word
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init demo "${1:-}"
# longer-word: a word that holds forbidden is not the word.
while IFS= read -r hit; do
  [ -n "${hit}" ] && arch_fail forbidden-word "says forbidden: ${hit}"
done < <(arch_read_production_code '(^|[^a-z])forbidden([^a-z]|$)')
arch_done
FN
  printf 'package a\n' >"${mini}/healthy/demo/base/a.go"
  cp -r "${mini}/healthy/demo/base" "${mini}/healthy/demo/longer-word.inside"
  printf 'package a\n\nvar s = "unforbiddenly"\n' >"${mini}/healthy/demo/longer-word.inside/b.go"
  cp -r "${mini}/healthy/demo/base" "${mini}/fixtures/demo/forbidden-word"
  printf 'package a\n\nvar s = "forbidden"\n' >"${mini}/fixtures/demo/forbidden-word/b.go"
}
mini_lint() { bash "${mini}/verify/lint-adl.sh" "${mini}/adl" "${repo}" "${mini}"; }
mini_trace() { bash "${mini}/verify/traceability.sh" "${mini}"; }
mini_fixtures() { bash "${mini}/verify/run-fixtures.sh" "${mini}"; }
mkmini
expect "lint accepts a rule with cases, DEFINE ... AS, reasons and indented lines" pass mini_lint
expect "traceability accepts a rule with cases" pass mini_trace
expect "fixtures accept a function that fails each tree for its own case and passes the healthy trees" pass mini_fixtures
mini_headline() { (cd "${mini}" && bash -c 'source fitness/lib/lib.sh; arch_init demo .; echo "${ADL_LINE}|${ARCH_CASES}"') | grep -qx 'NEVER \[demo\] the code says a forbidden word|forbidden-word longer-word'; }
expect "arch_init loads the joined headline and the case ids" pass mini_headline
# A function that fails exits 1, so its output is captured before it is matched (pipefail would fail the pipe).
case_tag() {
  local o
  o="$(bash "${mini}/fitness/demo.sh" "${mini}/fixtures/demo/forbidden-word" 2>&1)"
  grep -q '^FAIL \[demo/forbidden-word\] says forbidden' <<<"${o}"
}
expect "arch_fail names the case when its first word is a case id" pass case_tag
rule_tag() {
  local o
  o="$( (cd "${mini}" && bash -c 'source fitness/lib/lib.sh; arch_init demo .; arch_fail some message; arch_done') 2>&1)"
  grep -q '^FAIL \[demo\] some message' <<<"${o}"
}
expect "arch_fail names the rule when its first word is not a case id" pass rule_tag
subshell_fn() { (cd "${mini}" && bash -c 'source fitness/lib/lib.sh; arch_init demo .; x="$(arch_fail forbidden-word in a subshell)"; : "${x}"; while read -r _; do :; done < <(arch_fail forbidden-word in a process substitution); arch_done'); }
expect "a failure reported in a subshell still fails the function" fail subshell_fn
no_leftover() {
  mkdir -p "${work}/tmpdir"
  (cd "${mini}" && TMPDIR="${work}/tmpdir" bash -c 'source fitness/lib/lib.sh; arch_init demo .; arch_fail forbidden-word x; exit 3') 2>/dev/null
  [ -z "$(ls -A "${work}/tmpdir")" ]
}
expect "arch_init leaves no file behind when a function exits without arch_done" pass no_leftover
bad_pattern() {
  local o
  o="$( (cd "${mini}/fixtures/demo/forbidden-word" && bash -c 'source "$1/fitness/lib/lib.sh"; arch_read_production_code "(unclosed"' _ "${mini}") 2>&1)"
  grep -qi 'parenthes\|unmatched' <<<"${o}"
}
expect "a reader reports a pattern grep cannot read instead of taking it for no match" pass bad_pattern
subshell_count() {
  local o
  o="$(subshell_fn 2>&1)"
  grep -q '2 violation(s)' <<<"${o}"
}
expect "both failures reported in subshells are counted" pass subshell_count

mkmini; sed -i 's/arch_fail forbidden-word /arch_fail /' "${mini}/fitness/demo.sh"
expect "fixtures reject a function that fails without naming the case" fail mini_fixtures
mkmini; sed -i 's/^arch_done$/arch_fail longer-word "always"\narch_done/' "${mini}/fitness/demo.sh"
expect "fixtures reject a function that fails a second case on a tree" fail mini_fixtures
mkmini; sed -i -E "s/'[^']*forbidden[^']*'/forbidden/" "${mini}/fitness/demo.sh"
expect "fixtures reject a function that fails an allowed tree" fail mini_fixtures
mkmini; sed -i '/^# longer-word/d' "${mini}/fitness/demo.sh"
expect "traceability rejects a function that never names a case" fail mini_trace
mkmini; cp -r "${mini}/fixtures/demo/forbidden-word" "${mini}/fixtures/demo/no-such-case"
expect "traceability rejects a tree named for no case" fail mini_trace
mkmini; cp -r "${mini}/fixtures/demo/forbidden-word" "${mini}/healthy/demo/forbidden-word.x"
expect "traceability rejects a healthy tree that shows a NEVER case" fail mini_trace
mkmini; printf 'package a\n' >"${mini}/fixtures/demo/forbidden-word/c.go"
expect "traceability rejects a tree that is not the base plus one change" fail mini_trace
mkmini; rm -r "${mini}/healthy/demo/longer-word.inside"
expect "lint rejects an ASSERT case with no tree that passes" fail mini_lint
mkmini; rm -r "${mini}/fixtures/demo/forbidden-word"
expect "lint rejects a NEVER case with no tree that fails" fail mini_lint
mkmini; rm -r "${mini}/healthy/demo/base"
expect "lint rejects a rule with cases and no healthy base" fail mini_lint
mkmini; printf '%s\n' 'NEVER [demo/pattern] a line matches foo|bar' >>"${mini}/adl/t.adl"; mkdir -p "${mini}/fixtures/demo/pattern"
expect "lint rejects a regular-expression character in a case line" fail mini_lint
mkmini; printf '%s\n' 'WHEN nothing is read THEN [demo/nothing-read] the rule fails' >>"${mini}/adl/t.adl"; mkdir -p "${mini}/fixtures/demo/nothing-read"
expect "lint accepts a WHEN case named after THEN" pass mini_lint
mkmini; printf '%s\n' 'WHEN [demo/no-then] nothing is read' >>"${mini}/adl/t.adl"; mkdir -p "${mini}/fixtures/demo/no-then"
expect "lint rejects a WHEN case without THEN" fail mini_lint
mkmini; printf '%s\n' 'NEVER [demo/forbidden-word] the same case again' >>"${mini}/adl/t.adl"
expect "lint rejects a case id used twice" fail mini_lint
mkmini; printf '%s\n' 'NEVER [other/x] a case of a rule that is not here' >>"${mini}/adl/t.adl"
expect "lint rejects a case that does not follow its rule's headline" fail mini_lint
mkmini; printf '%s\n' '' '    an indented line after a blank line' >>"${mini}/adl/t.adl"
expect "lint rejects an indented line that continues nothing" fail mini_lint
mkmini; sed -i 's#AS scripts .github/workflows#AS scripts no/such/path#' "${mini}/adl/t.adl"
expect "lint rejects a DEFINE ... AS that names a path that does not exist" fail mini_lint
mkmini; sed -i 's#^DEFINE PLACE the scripts AS.*#DEFINE PLACE the scripts#' "${mini}/adl/t.adl"
expect "lint rejects a DEFINE without AS" fail mini_lint
mkmini; printf '%s\n' 'DEFINE SOURCE production-code AS the program sources' >"${mini}/adl/s.adl"
expect "lint accepts a DEFINE SOURCE that has its reader" pass mini_lint
mkmini; printf '%s\n' 'DEFINE SOURCE crystal-ball AS what will be' >"${mini}/adl/s.adl"
expect "lint rejects a DEFINE SOURCE with no reader in fitness/lib" fail mini_lint
mkmini; printf '%s\n' 'DEFINE COMPONENT nothing' 'DESCRIPTION no scope' 'DEFINE PLACE x AS scripts' 'DEFINE COMPONENT t2' 'DESCRIPTION d' 'DEFINE PLACE y AS scripts' 'ASSERT [t2r] r' >"${mini}/adl/z.adl"
expect "lint still rejects a component with no rule" fail mini_lint
real_sources() { bash "${arch}/verify/lint-adl.sh" | grep -q ' 7 sources '; }
expect "every source of adl/sources.adl has its reader" pass real_sources

# --- the agreement check: two functions agree on the rule's trees, and a different one does not ---
mkmini
agree_same() { cp "${mini}/fitness/demo.sh" "${work}/demo-b.sh"; ARCH_AGREE_REFS=none bash "${mini}/verify/agree.sh" demo "${mini}/fitness/demo.sh" "${work}/demo-b.sh"; }
expect "agree accepts two functions with the same verdict on every tree" pass agree_same
agree_differs() { sed -E "s/'[^']*forbidden[^']*'/forbidden/" "${mini}/fitness/demo.sh" >"${work}/demo-c.sh"; ARCH_AGREE_REFS=none bash "${mini}/verify/agree.sh" demo "${mini}/fitness/demo.sh" "${work}/demo-c.sh"; }
expect "agree rejects two functions that differ on a tree" fail agree_differs

# --- the evidence readers of fitness/lib/sources.sh: lines, never a verdict ---
src="${work}/src"
rm -rf "${src}"
mkdir -p "${src}/svc/src/test/java" "${src}/svc/src/main/java" "${src}/ollama" "${src}/web/node_modules/x" "${src}/web/build" \
  "${src}/chart/templates" "${src}/rec"
printf 'package a\n// openai in a comment\nvar x = "openai"\n' >"${src}/svc/main.go"
printf 'package a\nvar y = "openai"\n' >"${src}/svc/main_test.go"
printf 'class T { String s = "openai"; }\n' >"${src}/svc/src/test/java/T.java"
printf 'class ATest { String s = "openai"; }\n' >"${src}/svc/src/main/java/ATest.java"
printf 'import x from "openai";\n' >"${src}/web/node_modules/x/i.js"
printf 'import x from "openai";\n' >"${src}/web/build/out.js"
printf 'import x from "openai";\n' >"${src}/web/app.spec.ts"
printf 'module example.test/m\n' >"${src}/ollama/go.mod"
printf 'url=https://api.example.test\n# url=https://commented.example.test\n' >"${src}/svc/application.properties"
printf 'apiVersion: v2\nname: c\nversion: 0.0.0\n' >"${src}/chart/Chart.yaml"
printf 'image: nats\n# image: commented\n' >"${src}/chart/templates/d.yaml"
printf '{"items":[]}\n' >"${src}/rec/moots.json"
printf 'not json\n' >"${src}/rec/bad.json"
reader() { (cd "${src}" && bash -c 'source "$1/fitness/lib/lib.sh"; ARCH_START_DIR="$2"; shift 2; "$@"' _ "${arch}" "${src}" "$@"); }
code_lines() { [ "$(reader arch_read_production_code openai)" = './svc/main.go:3:var x = "openai"' ]; }
expect "production-code reads code and drops tests, comments, node_modules and build output" pass code_lines
code_case() { reader arch_read_production_code OPENAI | grep -q 'main.go:3:'; }
expect "production-code matches without regard to letter case" pass code_case
code_none() { (cd "${work}/awk" && bash -c 'source "$1/fitness/lib/lib.sh"; arch_read_production_code x' _ "${arch}"); }
expect "production-code exits 1 on a tree with no code" fail code_none
dep_text_only() { [ -z "$(reader arch_read_dependency_files ollama)" ] && reader arch_read_dependency_files example | grep -q '^./ollama/go.mod:1:'; }
expect "dependency-files matches the text of a line, never its path" pass dep_text_only
config_lines() { [ "$(reader arch_read_production_config example)" = './svc/application.properties:1:url=https://api.example.test' ]; }
expect "production-config reads properties and drops comment lines" pass config_lines
mkdir -p "${src}/.github/scripts" "${src}/svc/tests"
printf '#!/usr/bin/env bash\n# KUBEMOOT_X in a comment\nexport KUBEMOOT_X=1\n' >"${src}/.github/scripts/run.sh"
printf 'export KUBEMOOT_X=2\n' >"${src}/svc/tests/t.sh"
printf 'export KUBEMOOT_X=3\n' >"${src}/svc/check.test.sh"
script_lines() { [ "$(reader arch_read_shell_scripts kubemoot_x)" = './.github/scripts/run.sh:3:export KUBEMOOT_X=1' ]; }
expect "shell-scripts reads scripts, .github included, and drops tests and comment lines" pass script_lines
script_none() { (cd "${src}/chart" && bash -c 'source "$1/fitness/lib/lib.sh"; arch_read_shell_scripts' _ "${arch}"); }
expect "shell-scripts exits 1 on a tree with no script" fail script_none
chart_lines() { [ "$(reader arch_read_chart_files 'image')" = './chart/templates/d.yaml:1:image: nats' ]; }
expect "chart-files reads a chart's templates and drops comment lines" pass chart_lines
chart_none() { (cd "${src}/svc" && bash -c 'source "$1/fitness/lib/lib.sh"; arch_read_chart_files' _ "${arch}"); }
expect "chart-files exits 1 on a tree with no chart" fail chart_none
printf 'kind: Service\n' >"${src}/rendered.yaml"
rendered() { reader arch_read_rendered_chart chart | grep -qx 'kind: Service'; }
expect "rendered-chart reads the recorded render at the root" pass rendered
rm "${src}/rendered.yaml"
rendered_none() { reader arch_read_rendered_chart no-chart; }
expect "rendered-chart exits 1 with no render and no chart" fail rendered_none
# A chart with a file:// dependency renders from a copy, its dependency found, and the tree is left as it was.
mkdir -p "${src}/web/templates" "${src}/sub/templates"
printf 'apiVersion: v2\nname: web\nversion: 0.0.0\ndependencies:\n  - name: sub\n    version: 0.0.0\n    repository: file://../sub\n' >"${src}/web/Chart.yaml"
printf 'apiVersion: v2\nname: sub\nversion: 0.0.0\n' >"${src}/sub/Chart.yaml"
printf 'kind: Service\n' >"${src}/web/templates/s.yaml"
printf 'kind: ConfigMap\n' >"${src}/sub/templates/c.yaml"
before="$(cd "${src}" && find . | LC_ALL=C sort)"
rendered_copy() { local out; out="$(reader arch_read_rendered_chart web)" || return 1; grep -q 'kind: Service' <<<"${out}" && grep -q 'kind: ConfigMap' <<<"${out}"; }
rendered_untouched() { [ "$(cd "${src}" && find . | LC_ALL=C sort)" = "${before}" ]; }
if command -v helm >/dev/null; then
  expect "rendered-chart renders a chart and its file:// dependency" pass rendered_copy
  expect "rendered-chart leaves the tree it reads unchanged" pass rendered_untouched
fi
rm -rf "${src}/web" "${src}/sub"
recording() { reader arch_read_cluster rec moots | jq -e '.items == []' >/dev/null; }
expect "cluster reads a recording relative to where the function started" pass recording
recording_missing() { reader arch_read_cluster rec deployments; }
expect "cluster exits 1 on a missing recording" fail recording_missing
recording_bad() { reader arch_read_cluster rec bad; }
expect "cluster exits 1 on a recording that is not JSON" fail recording_bad

if [ "${failures}" -gt 0 ]; then echo "test-verify: ${failures} of ${n} cases failed" >&2; exit 1; fi
echo "test-verify: all ${n} cases behaved"
