#!/usr/bin/env bash
# Tests for kmctl-contract.sh with a fake kmoot: the all-good case, a missing flag, a failing
# --help, a missing file, a wrong Moot name, a Moot without allowAnonymous, an access/rbac.yaml
# naming another namespace, and a missing binary.
# Usage: bash test/quickstart/kmctl-contract.test.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0

# The fake lists every flag the contract names, less the one in FAKE_DROP_FLAG, and writes the
# scaffold `crew init` writes, spoiled as the FAKE_* variables say.
cat > "$work/kubectl-kmoot" <<'FAKE'
#!/usr/bin/env bash
help() {
  printf '  --plain  x\n  --yes  x\n  --model-server  x\n  --chart  x\n  --manifests  x\n  --version  x\n  --source  x\n  --insecure-registry  x\n'
  printf '  --archetype  x\n  --members  x\n  --moot  x\n  --no-input  x\n  --dir  x\n  -f, --filename  x\n'
  printf '  -q, --quiet  x\n  --timeout  x\n  --context  x\n  -n, --namespace  x\n'
}
scaffold() {
  local dir="${*: -1}"
  mkdir -p "$dir/contract/access"
  printf 'metadata:\n  name: %s\nspec:\n  door:\n    access:\n      %s\n' \
    "${FAKE_MOOT:-crew-contract}" "${FAKE_ANON-allowAnonymous: true}" > "$dir/contract-moot.yaml"
  printf 'metadata:\n  namespace: %s\n' "${FAKE_NS:-crew-contract}" > "$dir/contract/access/rbac.yaml"
  [ -n "${FAKE_NO_CREW:-}" ] || : > "$dir/contract/crew.yaml"
}
case "$*" in
  *--help*) [ -z "${FAKE_HELP_FAIL:-}" ] || exit 1; help | grep -v -- "${FAKE_DROP_FLAG:-^$}" || true ;;
  options) help | grep -v -- "${FAKE_DROP_FLAG:-^$}" || true ;;
  "crew init"*) scaffold "$@" ;;
esac
FAKE
chmod +x "$work/kubectl-kmoot"

# run_contract NAME WANT_RC WANT_TEXT [VAR=VALUE...]: run the contract against the fake.
run_contract() {
  local name="$1" want_rc="$2" want_text="$3" out rc=0
  shift 3
  out="$(env "$@" KMOOT_BIN="${KMOOT_UNDER_TEST:-$work/kubectl-kmoot}" bash "$here/kmctl-contract.sh" 2>&1)" || rc=$?
  if [ "$rc" = "$want_rc" ] && grep -qF -- "$want_text" <<<"$out"; then
    echo "ok   $name"
  else
    echo "FAIL $name: want rc=$want_rc and [$want_text], got rc=$rc: $out"; failures=$((failures + 1))
  fi
}

run_contract "the contract holds" 0 "kmctl-contract: PASS" FAKE_X=1
run_contract "a removed flag fails" 1 "kubectl kmoot install has no flag --yes" FAKE_DROP_FLAG=--yes
run_contract "a removed global flag fails" 1 "has no flag -n" FAKE_DROP_FLAG=--namespace
run_contract "a failing --help fails" 1 "--help failed" FAKE_HELP_FAIL=1
run_contract "a file crew init did not write fails" 1 "did not write contract/crew.yaml" FAKE_NO_CREW=1
run_contract "a Moot named wrongly fails" 1 "the Moot is not named for --moot" FAKE_MOOT=other
run_contract "a Moot without allowAnonymous fails" 1 "does not set allowAnonymous" FAKE_ANON=
run_contract "an rbac.yaml for another namespace fails" 1 "does not name the Moot's namespace" FAKE_NS=other
KMOOT_UNDER_TEST="$work/absent" run_contract "a missing binary exits 2" 2 "missing tool" FAKE_X=1

if [ "$failures" -ne 0 ]; then echo "$failures failed"; exit 1; fi
echo "all passed"
