#!/usr/bin/env bash
# Tests for how quickstart.sh chooses and checks its target: listing the user's contexts,
# parsing the answer, the flags and their environment equivalents, and every refusal. kubectl,
# helm and kind are fakes (test-fakes.sh); nothing touches a cluster.
# Usage: bash quickstart/target.test.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0
# shellcheck source-path=SCRIPTDIR source=test-fakes.sh
source "$here/test-fakes.sh"
make_fakes "$work"
export FAKE="$work/fake" KUBEMOOT_QUICKSTART_STATE_DIR="$work/state"
fake() { printf '%s\n' "${@:2}" >"$FAKE/$1"; }
reset() {
  : >"$FAKE/log"; rm -rf "$work/state"
  fake contexts alpha beta; fake current alpha; : >"$FAKE/unreachable"; fake minor 35
  : >"$FAKE/namespaces"; : >"$FAKE/crds"; fake storage true; : >"$FAKE/deny"; : >"$FAKE/releases"; : >"$FAKE/kind"
}

check() { # name, wanted substring, output
  if grep -qF -- "$2" <<<"$3"; then echo "ok   $1"; else echo "FAIL $1: want [$2] in:"; echo "$3"; failures=$((failures + 1)); fi
}
absent() { # name, unwanted substring, output
  if grep -qF -- "$2" <<<"$3"; then echo "FAIL $1: found [$2] in:"; echo "$3"; failures=$((failures + 1)); else echo "ok   $1"; fi
}
# run [ENV=VALUE...] -- ARGS...: the script's output and "rc=N". Standard input is /dev/null
# unless INPUT is set.
run() {
  local envs=()
  while [ "$1" != -- ]; do envs+=("$1"); shift; done; shift
  # The release guard is not under test here: an explicit chart version skips it.
  env PATH="$work/bin:$PATH" KUBEMOOT_CHART_VERSION=9.9.9 ${envs[@]+"${envs[@]}"} \
    bash "$here/quickstart.sh" "$@" <<<"${INPUT:-}" 2>&1 && echo "rc=0" || echo "rc=$?"
}

# ---- the choice parser, on its own ------------------------------------------------------------
# shellcheck source-path=SCRIPTDIR source=target.sh
source "$here/target.sh"
parse() { qs_parse_choice "$@" 2>/dev/null || echo bad; }
check "an empty answer is the new kind cluster" "1" "$(parse "" 3)"
check "a number in range is taken" "3" "$(parse " 3 " 3)"
check "zero is refused" "bad" "$(parse 0 3)"
check "past the last entry is refused" "bad" "$(parse 4 3)"
check "words are refused" "bad" "$(parse two 3)"
check "a negative number is refused" "bad" "$(parse -1 3)"

# ---- listing the contexts ---------------------------------------------------------------------
reset
export PATH="$work/bin:$PATH"
qs_load_contexts
check "the contexts are listed from kubectl" "alpha beta" "${QS_CONTEXTS[*]}"
fake contexts; : >"$FAKE/contexts"
qs_load_contexts
check "no contexts is an empty list" "0" "${#QS_CONTEXTS[@]}"
reset

# ---- marking what is created ----------------------------------------------------------------------
reset; fake namespaces nats kubemoot
STATE_FILE="$work/mark.state"; : >"$STATE_FILE"
qs_state_add "$STATE_FILE" namespace nats; qs_state_add "$STATE_FILE" namespace hello
qs_mark_namespaces
check "a namespace the install made is labelled" "label namespace nats kubemoot.ai/created-by=quickstart --overwrite" "$(cat "$FAKE/log")"
absent "a namespace that does not exist yet is not labelled" "label namespace hello" "$(cat "$FAKE/log")"
qs_mark_release nats nats
check "a Helm release's Secrets are labelled" "label secrets -n nats -l owner=helm,name=nats kubemoot.ai/created-by=quickstart --overwrite" "$(cat "$FAKE/log")"
reset

# ---- the menu ---------------------------------------------------------------------------------
out="$(run QUICKSTART_INTERACTIVE=1 --)"
check "the menu shows the current context" "Current context: alpha" "$out"
check "the menu offers a new kind cluster first, as the default" "1) a new kind cluster named kubemoot (default)" "$out"
check "the menu offers each existing context" "2) the existing context alpha (current)" "$out"
check "the menu offers the other context" "3) the existing context beta" "$out"
check "an empty answer makes a new kind cluster" "kind create cluster --name kubemoot" "$(cat "$FAKE/log")"
check "the current context is not an automatic choice" "STUB-PAST-TARGET" "$out"
absent "an empty answer does not preflight an existing context" "version -o json" "$(cat "$FAKE/log")"

reset
out="$(INPUT=3 run QUICKSTART_INTERACTIVE=1 --)"
check "choosing 3 installs into the second context" "cluster beta (state recorded" "$out"
absent "choosing a context creates no kind cluster" "kind create" "$(cat "$FAKE/log")"
reset
out="$(INPUT=9 run QUICKSTART_INTERACTIVE=1 --)"
check "an answer out of range is refused" "'9' is not a number from 1 to 3" "$out"
check "a refused answer exits 2" "rc=2" "$out"
reset
out="$(INPUT=x run QUICKSTART_INTERACTIVE=1 --)"
check "a word as the answer is refused" "is not a number from 1 to 3" "$out"

# ---- no terminal, no flag ----------------------------------------------------------------------
reset
out="$(run --)"
check "contexts and no terminal: refused with the flags to pass" "pass --context NAME or --new-kind" "$out"
check "the refusal exits 2" "rc=2" "$out"
absent "the refusal installs nothing" "kind create" "$(cat "$FAKE/log")"
reset; : >"$FAKE/contexts"
out="$(run --)"
check "no contexts: a new kind cluster is the only choice" "no kube contexts found: using a new kind cluster named kubemoot" "$out"
check "no contexts: the cluster is made without asking" "kind create cluster --name kubemoot" "$(cat "$FAKE/log")"

# ---- the flags and their environment equivalents -----------------------------------------------
reset
out="$(run -- --new-kind --kind-name demo)"
check "--new-kind makes the named cluster" "kind create cluster --name demo" "$(cat "$FAKE/log")"
check "--new-kind records that the quickstart created it" "cluster_created=true" "$(cat "$work/state/kind-demo.state")"
check "--new-kind records the kind name" "kind_name=demo" "$(cat "$work/state/kind-demo.state")"
check "--new-kind records the cluster fingerprint" "fingerprint_server=https://kind-demo.example.test:6443" "$(cat "$work/state/kind-demo.state")"
reset
out="$(run QUICKSTART_NEW_KIND=1 --)"
check "QUICKSTART_NEW_KIND is the same as --new-kind" "kind create cluster --name kubemoot" "$(cat "$FAKE/log")"
reset
out="$(run QUICKSTART_NEW_KIND=0 --)"
check "QUICKSTART_NEW_KIND=0 asks as usual" "no terminal to ask on" "$out"
reset
out="$(run -- --context beta)"
check "--context installs into that context" "cluster beta (state recorded" "$out"
check "--context records that the cluster is the user's" "cluster_created=false" "$(cat "$work/state/beta.state")"
check "--context records the namespaces it will create" "namespace=nats" "$(cat "$work/state/beta.state")"
check "--context records the releases it will create" "release=kubemoot-operator/kubemoot" "$(cat "$work/state/beta.state")"
absent "--context creates no kind cluster" "kind create" "$(cat "$FAKE/log")"
check "the user's current context is never switched" "config view --minify --flatten --context beta" "$(cat "$FAKE/log")"
absent "the user's current context is never set" "use-context" "$(cat "$FAKE/log")"
reset
out="$(run QUICKSTART_CONTEXT=beta --)"
check "QUICKSTART_CONTEXT is the same as --context" "cluster beta (state recorded" "$out"
reset
out="$(run -- --context gamma)"
check "an unknown context is refused" "no context named gamma in your kubeconfig" "$out"
check "an unknown context exits 2" "rc=2" "$out"
reset
out="$(run -- --context beta --new-kind)"
check "both flags are refused" "--context and --new-kind exclude each other" "$out"
reset
out="$(run -- --bogus)"
check "an unknown flag is refused" "unknown argument --bogus" "$out"
out="$(run -- --help)"
check "--help describes the flags" "--new-kind" "$out"

# ---- the refusals -------------------------------------------------------------------------------
reset; fake unreachable beta
out="$(run -- --context beta)"
check "an unreachable context is refused" "context beta is unreachable" "$out"
check "an unreachable refusal exits 2" "rc=2" "$out"
absent "an unreachable context is not installed into" "helm upgrade" "$(cat "$FAKE/log")"

reset; fake crds "customresourcedefinition.apiextensions.k8s.io/moots.kubemoot.ai"
out="$(run -- --context beta)"
check "installed CRDs: refused" "Kubemoot is already installed in context beta" "$out"
check "the refusal points at the uninstall" "uninstall.sh --context beta" "$out"
reset; fake releases kubemoot-operator/kubemoot
out="$(run -- --context beta)"
check "an installed operator release: refused" "Kubemoot is already installed in context beta" "$out"
check "an installed context is never written to" "0" "$(find "$work/state" -name '*.state' 2>/dev/null | wc -l | tr -d ' ')"
absent "an installed context is not touched" "helm upgrade" "$(cat "$FAKE/log")"

reset; fake crds "customresourcedefinition.apiextensions.k8s.io/moots.kubemoot.ai"
mkdir -p "$work/state"
printf 'context=beta\ncluster_created=false\nfingerprint_uid=uid-beta\nfingerprint_server=https://beta.example.test:6443\n' >"$work/state/beta.state"
out="$(run -- --context beta --rerun)"
check "--rerun goes on into an install the quickstart recorded" "cluster beta (state recorded" "$out"
check "the install records the cluster fingerprint" "fingerprint_uid=uid-beta" "$(cat "$work/state/beta.state")"
printf 'context=beta\ncluster_created=false\nfingerprint_uid=uid-OTHER\nfingerprint_server=https://beta.example.test:6443\n' >"$work/state/beta.state"
out="$(run -- --context beta --rerun)"
check "--rerun refuses a cluster with another kube-system UID" "Recorded: uid uid-OTHER, server https://beta.example.test:6443. Live: uid uid-beta, server https://beta.example.test:6443" "$out"
check "--rerun names the context it refused" "context beta is not the cluster the quickstart installed into" "$out"
check "a fingerprint mismatch exits 2" "rc=2" "$out"
printf 'context=beta\ncluster_created=false\nfingerprint_uid=uid-beta\nfingerprint_server=https://elsewhere.example.test:6443\n' >"$work/state/beta.state"
out="$(run -- --context beta --rerun)"
check "--rerun refuses a cluster behind another server URL" "Live: uid uid-beta, server https://beta.example.test:6443" "$out"
printf 'context=beta\ncluster_created=false\n' >"$work/state/beta.state"
out="$(run -- --context beta --rerun)"
check "--rerun refuses a record with no fingerprint" "has no cluster fingerprint" "$out"
printf 'context=beta\ncluster_created=false\nmoot=--all\n' >"$work/state/beta.state"
out="$(run -- --context beta --rerun)"
check "--rerun refuses a record holding a hostile value" "is not trusted (line 3: 'moot=--all')" "$out"
absent "a hostile record changes nothing" "helm upgrade" "$(cat "$FAKE/log")"
# kmctl install writes version= and optin= lines into the same record; the shell must still read it.
printf 'context=beta\ncluster_created=false\nversion=0.98.0-rc.5\noptin=source\noptin=allow-unsigned\noptin=insecure-registry\noptin=manifests-dir\n' >"$work/state/beta.state"
out="$(run -- --context beta --rerun)"
absent "a record with kmctl's version and optin lines is trusted" "is not trusted" "$out"
for bad in 'version=1.2' 'version=latest' 'version=1.2.3-beta.1' 'optin=anything' 'optin='; do
  printf 'context=beta\ncluster_created=false\n%s\n' "$bad" >"$work/state/beta.state"
  out="$(run -- --context beta --rerun)"
  check "a record holding $bad is refused" "is not trusted (line 3: '$bad')" "$out"
done
reset; fake crds "customresourcedefinition.apiextensions.k8s.io/moots.kubemoot.ai"
out="$(run -- --context beta --rerun)"
check "--rerun does not go into an install the quickstart did not record" "Kubemoot is already installed" "$out"

reset; fake minor 33
out="$(run -- --context beta)"
check "an old cluster is refused, naming the version" "Kubernetes 1.35 or later (the cluster runs 1.33" "$out"
reset; : >"$FAKE/storage"
out="$(run -- --context beta)"
check "no default StorageClass is named" "a default StorageClass" "$out"
reset; fake deny customresourcedefinitions.apiextensions.k8s.io namespaces
out="$(run -- --context beta)"
check "a missing CRD permission is named" "permission to create customresourcedefinitions" "$out"
check "a missing namespace permission is named" "permission to create namespaces" "$out"
check "a missing permission refuses with exit 2" "rc=2" "$out"
reset; fake minor 33; : >"$FAKE/storage"
out="$(run -- --context beta)"
check "every missing thing is named in one refusal (version)" "Kubernetes 1.35" "$out"
check "every missing thing is named in one refusal (storage)" "a default StorageClass" "$out"
absent "a refused context gets no state file" "context=beta" "$(cat "$work"/state/* 2>/dev/null || true)"

reset; fake kind demo
out="$(run -- --new-kind --kind-name demo)"
check "a kind cluster that exists is refused" "a kind cluster named demo already exists" "$out"
check "a kind cluster that exists is never recreated" "0" "$(grep -c 'kind create' "$FAKE/log" || true)"
reset
rm -f "$work/bin/kind"
out="$(env PATH="$work/bin:/usr/bin:/bin" KUBEMOOT_CHART_VERSION=9.9.9 bash "$here/quickstart.sh" --new-kind 2>&1 || true)"
check "a new kind cluster without kind is refused" "missing tool: kind" "$out"
make_fakes "$work"

# ---- the memory check -------------------------------------------------------------------------------
# A plain Linux, a WSL and a Mac, whatever machine runs the tests.
printf 'Linux version 6.6.0 (builder@host) (gcc)\n' >"$work/proc-linux"
printf 'Linux version 6.6.87.2-microsoft-standard-WSL2 (root@host) (gcc)\n' >"$work/proc-wsl"
LINUX=(QS_UNAME=Linux "QS_PROC_VERSION=$work/proc-linux"); WSL=(QS_UNAME=Linux "QS_PROC_VERSION=$work/proc-wsl"); MAC=(QS_UNAME=Darwin)
need=$((QS_BASE_MEMORY_MIB + QS_CPU_MODEL_MIB)); below=$((need - 512)); above=$((need + 512))
mem() { printf 'MemAvailable: %d kB\n' $(($1 * 1024)) >"$FAKE/meminfo"; }
macmem() { # MiB free as a vm_stat of 16 KiB pages
  printf 'Mach Virtual Memory Statistics: (page size of 16384 bytes)\nPages free: %d.\nPages inactive: 0.\nPages speculative: 0.\nPages wired down: 999999.\n' $(($1 * 64)) >"$FAKE/vm_stat"
}
check "the base is a positive number of MiB" "yes" "$([ "$QS_BASE_MEMORY_MIB" -gt 0 ] && echo yes)"
check "Linux reads MemAvailable" "1000" "$(mem 1000; env "${LINUX[@]}" bash -c "source $here/target.sh; qs_free_memory_mib")"
check "WSL is recognised from /proc/version" "wsl" "$(env "${WSL[@]}" bash -c "source $here/target.sh; qs_os")"
check "WSL reads the WSL VM's MemAvailable" "1000" "$(mem 1000; env "${WSL[@]}" bash -c "source $here/target.sh; qs_free_memory_mib")"
check "macOS sums free pages from vm_stat" "1792" "$(printf 'Mach Virtual Memory Statistics: (page size of 16384 bytes)\nPages free: 65536.\nPages inactive: 32768.\nPages speculative: 16384.\nPages wired down: 999999.\n' >"$FAKE/vm_stat"; env "${MAC[@]}" PATH="$work/bin:$PATH" bash -c "source $here/target.sh; qs_free_memory_mib")"
check "node memory of an existing context is summed in MiB" "49152" "$(printf '16Gi\n32Gi\n' >"$FAKE/node_memory"; qs_allocatable_mib alpha)"
check "allocatable memory in Ki is read" "8192" "$(printf '8388608Ki\n' >"$FAKE/node_memory"; qs_allocatable_mib alpha)"

check "qs_gb prints GB with one decimal" "1.5 GB" "$(qs_gb 1536)"
check "milli-bytes and decimals in node memory are read" "2048" "$(printf '2147483648000m\n' >"$FAKE/node_memory"; qs_allocatable_mib alpha)"
check "decimal Gi is read" "1536" "$(printf '1.5Gi\n' >"$FAKE/node_memory"; qs_allocatable_mib alpha)"
check "a quantity it cannot read gives no number" "" "$(printf '16Gi\nbanana\n' >"$FAKE/node_memory"; qs_allocatable_mib alpha)"
check "no node lines give no number" "" "$(: >"$FAKE/node_memory"; qs_allocatable_mib alpha)"
reset; : >"$FAKE/node_memory"
out="$(run "${LINUX[@]}" -- --context beta)"
check "unreadable node memory does not refuse: the install goes on" "STUB-PAST-TARGET" "$out"
check "unreadable node memory says so" "cannot read how much memory is allocatable on the nodes of beta" "$out"
reset; : >"$FAKE/meminfo"
out="$(run "${LINUX[@]}" -- --new-kind)"
check "unreadable free memory says so and goes on" "cannot read how much memory is free on this machine" "$out"
check "unreadable free memory does not refuse" "kind create cluster" "$(cat "$FAKE/log")"
reset; mem "$below"
out="$(run "${LINUX[@]}" -- --new-kind)"
check "Linux below the minimum: stops with exit 2" "rc=2" "$out"
check "Linux below the minimum: says how much is free" "not enough memory: $(qs_gb "$below") free on this machine" "$out"
check "Linux below the minimum: says how much is needed" "needs at least $(qs_gb "$need")" "$out"
check "Linux below the minimum: says nothing was changed" "Nothing was changed" "$out"
check "Linux below the minimum: says what to do" "Close other applications" "$out"
check "Linux below the minimum: offers an existing context" "choose an existing context" "$out"
absent "Linux below the minimum: no cluster was made" "kind create cluster" "$(cat "$FAKE/log")"
reset; mem "$above"
out="$(run "${LINUX[@]}" -- --new-kind)"
check "Linux above the minimum: says how much is free" "memory: " "$out"
check "Linux above the minimum: goes on to the first change" "kind create cluster --name kubemoot" "$(cat "$FAKE/log")"
reset; mem "$below"
out="$(run "${WSL[@]}" -- --new-kind)"
check "WSL below the minimum: names .wslconfig" ".wslconfig" "$out"
check "WSL below the minimum: names wsl --shutdown" "wsl --shutdown" "$out"
reset; mem "$above"
check "WSL above the minimum: goes on" "kind create cluster" "$(run "${WSL[@]}" -- --new-kind >/dev/null; cat "$FAKE/log")"
reset; macmem "$below"
out="$(run "${MAC[@]}" -- --new-kind)"
check "macOS below the minimum: stops" "rc=2" "$out"
check "macOS below the minimum: names Docker Desktop" "Docker Desktop" "$out"
reset; macmem "$above"
check "macOS above the minimum: goes on" "kind create cluster" "$(run "${MAC[@]}" -- --new-kind >/dev/null; cat "$FAKE/log")"
reset; mem 100; printf '64Gi\n' >"$FAKE/node_memory"
out="$(run "${LINUX[@]}" -- --context beta)"
check "an existing context is judged by its own memory, not the host's" "allocatable on the nodes of beta" "$out"
check "an existing context with room goes on" "STUB-PAST-TARGET" "$out"
reset; printf '4Gi\n' >"$FAKE/node_memory"
out="$(run "${LINUX[@]}" -- --context beta)"
check "an existing context below the minimum stops" "not enough memory: 4.0 GB allocatable on the nodes of beta" "$out"
check "an existing context below the minimum stops with exit 2" "rc=2" "$out"
mem 32768; rm -f "$FAKE/node_memory"

[ "$failures" -eq 0 ] || { echo "$failures failed"; exit 1; }
echo "all passed"
