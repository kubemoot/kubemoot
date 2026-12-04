#!/usr/bin/env bash
# tier: short
# Tests for native-check-scope.sh: which changed paths make the native image check run.
# Usage: bash .github/scripts/test-native-check-scope.sh   (exit 0 = all passed)
set -euo pipefail

script="$(cd "$(dirname "$0")" && pwd)/native-check-scope.sh"
failures=0
# expect NAME WANT PATH...: WANT is the exit code (0 = check the native image, 1 = skip it).
expect() {
  local name="$1" want="$2" got=0
  shift 2
  printf '%s\n' "$@" | bash "${script}" || got=$?
  if [ "${want}" = "${got}" ]; then echo "ok   ${name}"; else echo "FAIL ${name}: want exit ${want} got ${got}"; failures=$((failures + 1)); fi
}

expect "a new main source file" 0 agent-runtime/src/main/java/ai/kubemoot/agent/newpkg/Anything.java
expect "an existing main source file" 0 agent-runtime/src/main/java/ai/kubemoot/agent/nats/Consumer.java
expect "a main resource" 0 agent-runtime/src/main/resources/prompts/x.txt
expect "the application properties" 0 agent-runtime/src/main/resources/application.properties
expect "the native image configuration" 0 agent-runtime/src/main/resources/META-INF/native-image/reflect-config.json
expect "the build file" 0 agent-runtime/build.gradle.kts
expect "the settings file" 0 agent-runtime/settings.gradle.kts
expect "gradle properties" 0 agent-runtime/gradle.properties
expect "the gradle wrapper" 0 agent-runtime/gradle/wrapper/gradle-wrapper.properties
expect "a placement-core source file the build includes" 0 placement-core/src/main/java/ai/kubemoot/placement/Policy.java
expect "the native build action" 0 .github/actions/build-agent-runtime-native/action.yml
expect "the native check script" 0 .github/scripts/run-native-check.sh
expect "this scope script" 0 .github/scripts/native-check-scope.sh
expect "the workflow" 0 .github/workflows/ci-agent-runtime.yaml
expect "one native path among others" 0 docs/x.md agent-runtime/src/main/java/A.java operator/api/x.go
expect "an agent-runtime test" 1 agent-runtime/src/test/java/ai/kubemoot/agent/AnyTest.java
expect "agent-runtime docs" 1 agent-runtime/README.md
expect "the operator" 1 operator/internal/controller/x.go
expect "a similarly named directory" 1 agent-runtime-extras/src/main/java/A.java
expect "no change" 1

[ "${failures}" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
