# Generate the Kubemoot architecture fitness functions

> This prompt generates the executable half of Kubemoot's own architecture: one deterministic
> fitness function per rule in `architecture/adl/`, the violation fixtures that prove each function
> fires, and the shared helpers. It is published as provenance. The ADL is the rule, written by
> the maintainers and never generated. Submit this prompt to a fresh AI code-generation session in the root of the
> repository and review the diff as you would any code. No model runs in CI: CI runs what this
> prompt wrote.
>
> The pattern is the one in the Architecture as Code book's Make the Grade repository: `adl/`,
> then this prompt, then `fitness/`. The difference is the tier. Kubemoot's functions are all
> deterministic scripts, because they run on every pull request.

## What you may write and what you may not

You write `architecture/fitness/` (the functions and `fitness/lib/`), `architecture/fixtures/`, `architecture/healthy/` and
`architecture/surface/inventory.txt` (by running the inventory generator, never by hand). You do not
write or change `architecture/adl/` (the rules), `architecture/verify/` (the four checks that judge
your output, so a generator cannot loosen the tests it is graded by), `architecture/prompts/` or any
file outside `architecture/`. If a rule cannot be checked as written, stop and report it; do not
change the rule or weaken the function.

Read first: every file in `architecture/adl/`, then `architecture/verify/lint-adl.sh`,
`traceability.sh` and `run-fixtures.sh`, which define what your output must satisfy.

## One rule, one function

For every rule line (`ASSERT`, `NEVER` or `WHEN`) in `adl/*.adl` that is not followed by a
`CHECKED IN <repo>` line, write `fitness/<id>.sh`, where `<id>` is the id in square brackets:

- Line 2 is `# Rule: <id>`. Line 3 is `# ADL: ` followed by the rule's ADL line, copied exactly.
- It sources `fitness/lib/lib.sh`, calls `arch_init <id> "${1:-}"`, reports each violation with
  `arch_fail`, and ends with `arch_done`. The first argument is the root to check (default: the
  repository). It exits 0 when the rule holds and 1 on a violation, naming the file or line.
- Deterministic: no network except what the rule needs (the operator's `make manifests generate`),
  no model, no clock, the same answer on the same tree. A function that finds nothing to check
  because a file it reads is missing fails; it never passes vacuously.
- A rule about a pull request reads the base from `ARCH_BASE` and the commit messages from
  `git log "${ARCH_BASE}..HEAD"`. A decision is recorded by `feat!:`, a `BREAKING CHANGE:` footer or a
  `Removes:` footer (`arch_has_marker`). Without `ARCH_BASE` the function says so and checks what it can.
- Keep each function under cyclomatic complexity 10; it is shell, so keep it short and
  push a repeated check into `lib/lib.sh`.

## Runtime rules

A rule followed by `RUNS IN integration-test` checks the running system. Its function says
`# Tier: runtime` under its quote, reads the cluster with `kubectl get -o json` when given no argument,
and reads recordings (`moots.json`, `deployments.json`, `endpointslices.json`) from a directory when
given one. Put the check in a `jq` file under `fitness/lib/` and print one violation per unhealthy
object, naming the condition and its message. Write the violation fixtures as recordings of an
unhealthy cluster, and one healthy recording of a real cluster (names neutral) under
`architecture/healthy/<id>/`, which the function must pass. Never call the cluster on a pull request.
A rule can have a static half and a live half in one function (`embeddings-follow-model`): the static half always
reads a source tree; the live half reads the cluster with no argument and the recordings in a directory (named by
the files it holds, here `ragsources.json` and `embeddingmodels.json`) when given one. An argument that is a source
tree is the static half alone, which is how the source fixtures run.

## Engines: the adoption test

Do not build what exists. A function is a thin caller of an engine where one fits:

| Rule shape | Engine |
|---|---|
| Go package dependency rules | depguard in golangci-lint or arch-go, when a rule is about imports. The Go `internal` rule already stops a component importing a store backend at compile time; the name scan stays a script |
| TypeScript module rules | dependency-cruiser, only when a TypeScript rule needs it |
| Rendered manifest rules | conftest with Rego, only when a manifest rule needs it |
| Generated files | the repository's own `make manifests generate` and `git status` |
| Names in shipped files | the repository's own `scripts/check-neutral-names.sh` |
| Java test methods JUnit would skip | an awk scan of the `*Test.java` files; ArchUnit selects methods by annotation, so it cannot find a method that lost it |
| Everything else | a small script, like `.github/scripts/test-bucket-names.sh` |

Name the engine in the function's opening comment. Use `jq`, `yq`, `grep` and `awk` only; no Python.

## The surface inventory

`fitness/lib/surface-inventory.sh` prints the surface users rely on, one `kind<TAB>name` line each,
sorted: Go HTTP routes by component, the dashboard's route files and their methods, MCP tool names,
CRD fields (`<Kind>.<path>` from `operator/config/crd/bases`) and chart values (from each chart's
`values.yaml`). `architecture/surface/inventory.txt` is its output, committed. A line leaves the
inventory only in a pull request with a recorded decision.

## Violation fixtures

For every function write `architecture/fixtures/<id>/<case>/`, one directory per way the rule is
broken, each a violation the function must fail on:

- A directory tree that is used as the root: the smallest files that violate the rule.
- Or a `setup.sh` that builds the root in the directory it is given, for rules that need a git
  history (source `fixtures/git-helper.sh`; write the base commit to `.arch-base`).
- Cover each branch of the function that can fail, not only the first. A function with three ways to fail has three
  cases.

`verify/run-fixtures.sh` requires exit 1 and a `FAIL [<id>]` line. A function that passes its own
violation fails the build.

## Punctuation

ASCII only in every file, and in every filename (letters, digits, hyphen, underscore, period). Never an
em dash (U+2014) or an en dash (U+2013). No names of any particular install. US English.

## Provenance

The functions in this repository were written by an AI coding agent from this prompt and reviewed by
the maintainers. When a rule changes, change the ADL,
then regenerate from this prompt. When a function must change without its rule changing, change this
prompt and regenerate. A hand edit to a generated file is overwritten and is rejected in review.
