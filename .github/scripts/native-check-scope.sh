#!/usr/bin/env bash
# Decides whether a pull request can break the agent-runtime native image, from the changed paths
# on stdin (one per line): exit 0 when the native image needs building and checking, 1 when not.
#
# Every source change of agent-runtime counts (src/main/ holds the code, resources and the
# native configuration), as do the build files, the placement-core build agent-runtime
# includes, and the check itself. Tests (src/test/) and docs do not reach the native binary.
# Used by the native-scope job of ci-agent-runtime.yaml.
#
# Usage: git diff --name-only origin/main...HEAD | .github/scripts/native-check-scope.sh
set -euo pipefail

pattern='^(agent-runtime/(src/main/|build\.gradle\.kts$|settings\.gradle\.kts$|gradle\.properties$|gradle/)|placement-core/(src/main/|build\.gradle\.kts$|settings\.gradle\.kts$|gradle\.properties$|gradle/)|\.github/actions/build-agent-runtime-native/|\.github/scripts/(run-native-check\.sh|stub-mcp-server\.py|check-native-target\.sh|native-check-scope\.sh)|\.github/workflows/ci-agent-runtime\.yaml)'

# Not grep -q: it exits at the first match and a still-writing git diff would get SIGPIPE.
grep -E "${pattern}" >/dev/null
