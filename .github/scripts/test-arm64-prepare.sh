#!/usr/bin/env bash
# Tests for the arm64-prepare-*.sh scripts (the application staging of the shared hosted arm64 job), with fakes
# for the Go build, the Gradle build and the native checks.
# Usage: bash .github/scripts/test-arm64-prepare.sh   (exit 0 = all passed)
# shellcheck disable=SC2016
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
failures=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi; }
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
export GITHUB_SHA=0123456789abcdef0123456789abcdef01234567

# fresh: a new APP_DIR and ARGS_FILE, and a repository directory to run in.
fresh() {
  rm -rf "${work}/repo" "${work}/app"; mkdir -p "${work}/repo" "${work}/app"
  : > "${work}/args"
  export APP_DIR="${work}/app" ARGS_FILE="${work}/args"
  cd "${work}/repo"
}
# runs SCRIPT ARGS...: exit status of the script.
runs() { local rc=0 s="$1"; shift; bash "${here}/${s}" "$@" >"${work}/out" 2>&1 || rc=$?; echo "$rc"; }
args() { tr '\n' ' ' < "${ARGS_FILE}"; }

# ---- go
cat > "${work}/gobuild" <<'FAKE'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "${GOLOG}"
out="${@: -2:1}"; echo binary > "$out"
FAKE
export GOLOG="${work}/go.log" GO_BUILD_STATIC="${work}/gobuild"
fresh; mkdir -p svc; echo "module x" > svc/go.mod
check "go: a build succeeds" 0 "$(runs arm64-prepare-go.sh --module svc --package ./cmd/x/ --binary x --version-var main.Version)"
check "go: the binary is staged and executable" yes "$([ -x "${APP_DIR}/x" ] && echo yes || echo no)"
check "go: it builds for arm64 and stamps the 8-character commit" 1 "$(grep -c -- '--goarch arm64 --x main.Version=01234567 ' "${GOLOG}")"
check "go: the process is the binary" 1 "$(args | grep -c 'BP_PROCFILE_DEFAULT_PROCESS=/workspace/x ')"
check "go: the static run image and Procfile buildpack" 1 "$(args | grep -c -- '--run-image run-static --buildpack paketo-buildpacks/procfile')"
check "go: the OCI revision is the commit" 1 "$(args | grep -c "BP_OCI_REVISION=${GITHUB_SHA}")"
fresh; mkdir svc; echo "module x" > svc/go.mod; : > "${GOLOG}"
check "go: no version-var stamps nothing" 0 "$(runs arm64-prepare-go.sh --module svc --package . --binary x)"
check "go: ... and passes no --x" 0 "$(grep -c -- '--x' "${GOLOG}" || true)"
fresh; mkdir svc; echo m > svc/go.mod
check "go: a bad binary name is refused" 1 "$(runs arm64-prepare-go.sh --module svc --package . --binary '../x')"
check "go: a bad version-var is refused" 1 "$(runs arm64-prepare-go.sh --module svc --package . --binary x --version-var 'a b')"
check "go: a module without go.mod is refused" 1 "$(runs arm64-prepare-go.sh --module nomod --package . --binary x)"
check "go: an unknown option is refused" 1 "$(runs arm64-prepare-go.sh --nope)"

# ---- paketo
cat > "${work}/pba" <<'FAKE'
#!/usr/bin/env bash
printf -- '--env\nBP_X=1\n'
FAKE
export PAKETO_BUILD_ARGS="${work}/pba"
fresh; mkdir -p ctx; echo BP_X=1 > ctx/buildpacks.env; echo run > ctx/start.sh
check "paketo: a build succeeds" 0 "$(runs arm64-prepare-paketo.sh --context ctx --builder b --run-image r --license MIT --executables start.sh --buildpacks a/b c/d)"
check "paketo: the context is staged" yes "$([ -f "${APP_DIR}/start.sh" ] && echo yes || echo no)"
check "paketo: the executable is executable" yes "$([ -x "${APP_DIR}/start.sh" ] && echo yes || echo no)"
check "paketo: the env file arguments come first" 1 "$(args | grep -c '^--env BP_X=1 --buildpack a/b --buildpack c/d --builder b --run-image r ')"
check "paketo: the license is the label" 1 "$(args | grep -c 'BP_OCI_LICENSES=MIT')"
check "paketo: a missing executable is refused" 1 "$(runs arm64-prepare-paketo.sh --context ctx --builder b --run-image r --license MIT --executables nope.sh)"
check "paketo: a context without buildpacks.env is refused" 1 "$(mkdir -p bare; runs arm64-prepare-paketo.sh --context bare --builder b --run-image r --license MIT)"
check "paketo: an artifact without a stage script is refused" 1 "$(runs arm64-prepare-paketo.sh --context ctx --builder b --run-image r --license MIT --artifact a)"
check "paketo: the refusal says what to name" 1 "$(grep -c -- '--stage must name' "${work}/out")"
printf '#!/usr/bin/env bash\necho staged > "$1/staged.txt"\n' > stage.sh
check "paketo: a stage script runs into the directory" 0 "$(runs arm64-prepare-paketo.sh --context ctx --builder b --run-image r --license MIT --artifact a --stage stage.sh)"
check "paketo: ... and its files are staged" yes "$([ -f "${APP_DIR}/staged.txt" ] && echo yes || echo no)"
mkdir -p .github/scripts
printf '#!/usr/bin/env bash\necho staged > "$1/dot.txt"\n' > .github/scripts/stage.sh
check "paketo: a stage script under .github runs" 0 "$(runs arm64-prepare-paketo.sh --context ctx --builder b --run-image r --license MIT --artifact a --stage .github/scripts/stage.sh)"
check "paketo: ... and its files are staged" yes "$([ -f "${APP_DIR}/dot.txt" ] && echo yes || echo no)"
check "paketo: a stage script above the checkout is refused" 1 "$(runs arm64-prepare-paketo.sh --context ctx --builder b --run-image r --license MIT --artifact a --stage .github/../../stage.sh)"
check "paketo: ... by the guard on .., not as a missing file" 1 "$(grep -c 'leaves the checkout' "${work}/out")"
check "paketo: a bad buildpack id is refused" 1 "$(runs arm64-prepare-paketo.sh --context ctx --builder b --run-image r --license MIT --buildpacks 'a b')"

# ---- jar
fresh; mkdir -p dl jarsrc; echo hi > jarsrc/app.txt; (cd jarsrc && zip -q ../dl/app.jar app.txt)
export DOWNLOAD_DIR="${PWD}/dl"
check "jar: a build succeeds" 0 "$(runs arm64-prepare-jar.sh --java-version 25)"
check "jar: the jar is exploded" yes "$([ -f "${APP_DIR}/app.txt" ] && echo yes || echo no)"
check "jar: the JVM version is set" 1 "$(args | grep -c 'BP_JVM_VERSION=25 ')"
check "jar: the tiny run image is used" 1 "$(args | grep -c -- '--run-image run-tiny')"
check "jar: a bad java version is refused" 1 "$(runs arm64-prepare-jar.sh --java-version 2x)"
cp dl/app.jar dl/b.jar
check "jar: two jars are refused" 1 "$(runs arm64-prepare-jar.sh --java-version 25)"

# ---- native
mkdir -p "${work}/checks"
for c in check-native-target.sh run-native-check.sh check-native-boot.sh check-native-libs.sh; do
  printf '#!/usr/bin/env bash\necho "%s $* PLATFORM=${PLATFORM:-}" >> "${CHECKLOG}"\n' "$c" > "${work}/checks/${c}"
done
printf '#!/usr/bin/env bash\nmkdir -p build; echo native > build/x-runner\n' > "${work}/gradle"
chmod +x "${work}"/checks/* "${work}/gradle"
export NATIVE_CHECKS_DIR="${work}/checks" GRADLE="${work}/gradle" CHECKLOG="${work}/checks.log"
for comp in agent-runtime placement-service; do
  fresh; : > "${CHECKLOG}"; mkdir -p "${comp}/src/main/buildpacks"; echo "web: ./application" > "${comp}/src/main/buildpacks/Procfile"; echo "#!/bin/sh" > "${comp}/gradlew"
  check "native ${comp}: a build succeeds" 0 "$(runs arm64-prepare-native.sh --component "${comp}")"
  check "native ${comp}: the binary is staged as application" yes "$([ -f "${APP_DIR}/application" ] && echo yes || echo no)"
  check "native ${comp}: the Procfile is staged" yes "$([ -f "${APP_DIR}/Procfile" ] && echo yes || echo no)"
  check "native ${comp}: the machine target is checked" 1 "$(grep -c "check-native-target.sh ${comp}/build" "${CHECKLOG}")"
  check "native ${comp}: the libraries are checked against the arm64 run image" 1 "$(grep -c 'check-native-libs.sh .* run-tiny PLATFORM=linux/arm64' "${CHECKLOG}")"
done
check "native: placement-service boots with its own config" 1 "$(grep -c 'check-native-boot.sh .* 18080 NATS_URL=' "${CHECKLOG}")"
fresh; : > "${CHECKLOG}"; mkdir -p agent-runtime/src/main/buildpacks; echo p > agent-runtime/src/main/buildpacks/Procfile; echo "#!/bin/sh" > agent-runtime/gradlew
runs arm64-prepare-native.sh --component agent-runtime >/dev/null
check "native: agent-runtime runs the stub MCP check" 1 "$(grep -c 'run-native-check.sh' "${CHECKLOG}")"
check "native: a component that is not native is refused" 1 "$(runs arm64-prepare-native.sh --component dashboard)"
check "native: a missing component is refused" 1 "$(rm -rf agent-runtime; runs arm64-prepare-native.sh --component agent-runtime)"

# ---- the contract
unset APP_DIR ARGS_FILE
check "a script without APP_DIR is refused" 1 "$(runs arm64-prepare-jar.sh --java-version 25)"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all arm64-prepare tests passed"
