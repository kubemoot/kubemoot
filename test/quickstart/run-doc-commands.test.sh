#!/usr/bin/env bash
# Tests for run-doc-commands.sh against a stub extractor: commands run in order with set -e
# semantics, a failure stops the run and names the page and line, opt-outs are listed in the
# summary and not run, and an extractor error, an empty extraction or a hung command fail.
# Usage: bash test/quickstart/run-doc-commands.test.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
script="$here/run-doc-commands.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0
tab=$'\t'

ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; failures=$((failures + 1)); }
expect_ok() { local n="$1"; shift; if "$@" >"$work/out" 2>&1; then ok "$n"; else bad "$n"; sed 's/^/  /' "$work/out"; fi; }
expect_fail() { local n="$1"; shift; if "$@" >"$work/out" 2>&1; then bad "$n"; sed 's/^/  /' "$work/out"; else ok "$n"; fi; }
# expect_true NAME CMD...: the command succeeds (a plain check, nothing is run through the script).
expect_true() { local n="$1"; shift; if "$@"; then ok "$n"; else bad "$n"; fi; }
# output_has NAME TEXT: the last command's output contains the text.
output_has() { if grep -qF -- "$2" "$work/out"; then ok "$1"; else bad "$1"; sed 's/^/  /' "$work/out"; fi; }

# fake kmctl and kubectl: each appends its arguments, one line per call, to $work/log, and fails when asked to "fail".
mkdir -p "$work/bin"
for tool in kmctl kubectl; do
  cat >"$work/bin/$tool" <<'FAKE'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"${FAKE_LOG:?}"
[ "${1:-}" != fail ] || exit 1
[ "${1:-}" != read ] || read -r _ || true
[ "${1:-}" != hang ] || sleep 30
FAKE
  chmod +x "$work/bin/$tool"
done
export FAKE_LOG="$work/log"
export PATH="$work/bin:$PATH"

# docs RECORDS: a fake docs checkout whose extractor prints RECORDS (or fails when RECORDS is "FAIL").
docs() {
  rm -rf "$work/docs"
  mkdir -p "$work/docs/scripts"
  cat >"$work/docs/scripts/extract-commands.sh" <<'STUB'
#!/usr/bin/env bash
if [ "$(cat "$(dirname "$0")/records")" = FAIL ]; then echo "extract-commands: page:1: broken" >&2; exit 1; fi
cat "$(dirname "$0")/records"
STUB
  chmod +x "$work/docs/scripts/extract-commands.sh"
  printf '%s' "$1" >"$work/docs/scripts/records"
  : >"$work/docs/scripts/doc-command-values.tsv"
}
run() { env GITHUB_STEP_SUMMARY="$work/summary" DOC_PAGES="a.md b.md" "$@" bash "$script" "$work/docs"; }

: >"$work/summary"
docs "run${tab}a.md:3${tab}kubectl get one
run${tab}a.md:9${tab}kmctl get two
skip${tab}b.md:4${tab}port-forward runs until stopped${tab}kubectl port-forward x"
expect_ok "commands run and opt-outs are skipped" run DOCS_SHA=abc123
expect_true "the commands ran in order" test "$(cat "$work/log")" = "$(printf 'get one\nget two')"
expect_true "the summary lists the opt-out and its reason" grep -qF "port-forward runs until stopped" "$work/summary"
expect_true "the summary counts both" grep -qF "Ran 2 documented commands, opted out 1." "$work/summary"
expect_true "the summary names the docs commit" grep -qF "Docs commit: \`abc123\`" "$work/summary"

rm -f "$work/log"
docs "run${tab}a.md:3${tab}kubectl get one
run${tab}a.md:9${tab}kubectl fail
run${tab}a.md:12${tab}kubectl get three"
expect_fail "a failing command fails the run" run
output_has "the failure names the page and line" "a.md:9"
expect_true "nothing runs after the failure" test "$(cat "$work/log")" = "$(printf 'get one\nfail')"

docs "run${tab}a.md:3${tab}kubectl read"
expect_ok "a command reads no terminal (end of file, not a hang)" run

docs "run${tab}a.md:3${tab}kubectl hang"
expect_fail "a hung command is stopped by the safety net" run DOC_COMMAND_TIMEOUT=1

# a * in a page is an argument, not a list of files
touch "$work/docs-glob-file"
rm -f "$work/log"
docs "run${tab}a.md:3${tab}kubectl get *"
cd "$work"
expect_ok "a star is passed as it is" run
cd - >/dev/null
expect_true "no globbing" test "$(cat "$work/log")" = "get *"

# a malicious docs line never executes
while IFS= read -r evil; do
  rm -f "$work/log" "$work/pwned"
  docs "run${tab}a.md:3${tab}${evil}"
  expect_fail "a malicious line is refused: ${evil}" run
  output_has "the refusal names the page and line" "a.md:3: not a plain kmctl or kubectl command"
  expect_true "and nothing ran: ${evil}" test ! -e "$work/pwned" -a ! -e "$work/log"
done <<EVIL
kubectl get x; touch $work/pwned
kubectl get x && touch $work/pwned
kubectl get x | touch $work/pwned
kubectl get \$(touch $work/pwned)
kubectl get \`touch $work/pwned\`
kubectl get x > $work/pwned
touch $work/pwned
echo kubectl get x
EVIL

docs "FAIL"
expect_fail "an extractor error fails the run" run
output_has "the extractor's message reaches the log" "page:1: broken"

docs ""
expect_fail "pages with no commands fail the run" run

docs "bogus${tab}a.md:1${tab}x"
expect_fail "an unknown record fails the run" run

rm -rf "$work/docs"
expect_fail "a missing extractor fails the run" run

if [ "$failures" -eq 0 ]; then echo "all passed"; else echo "$failures failed"; exit 1; fi
