#!/usr/bin/env bash
# Tests for quickstart-rehearsal-registry.sh with crane, helm, docker, kind and curl stubbed.
# Usage: bash .github/scripts/test-quickstart-rehearsal-registry.sh   (exit 0 = all passed)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
reg="${here}/quickstart-rehearsal-registry.sh"
root="$(mktemp -d)"
trap 'rm -rf "$root"' EXIT
mkdir -p "${root}/bin" "${root}/export/images" "${root}/state"
for tool in helm docker curl; do
  cat > "${root}/bin/${tool}" <<EOF2
#!/usr/bin/env bash
echo "${tool} \$*" >> "\$LOG"
[ "${tool}" != docker ] || [ "\$1" != inspect ] || echo "\${STUB_GATEWAY-172.18.0.1}"
[ "${tool}" != docker ] || [ "\$1" != exec ] || [ "\$2" != -i ] || cat >> "\$LOG"
EOF2
done
# The registry answers only once it has started, as a real one does: the curl stub succeeds
# after the background crane stub has logged its start, so no check races the start.
cat >> "${root}/bin/curl" <<'EOF2'
grep -q '^crane registry serve' "$LOG"
EOF2
cat > "${root}/bin/crane" <<'EOF2'
#!/usr/bin/env bash
echo "crane $*" >> "$LOG"
case "$1" in
  registry) sleep 30 ;;
  push) [ -z "${PUSH_FAIL:-}" ] ;;
  digest) echo "${STUB_DIGEST}" ;;
esac
EOF2
cat > "${root}/bin/kind" <<'EOF2'
#!/usr/bin/env bash
echo "kind $*" >> "$LOG"
printf 'kubemoot-control-plane\nkubemoot-worker\n'
EOF2
chmod +x "${root}/bin/"*
export PATH="${root}/bin:${PATH}" LOG="${root}/calls.log" STATE_DIR="${root}/state" REGISTRY=localhost:5001/kubemoot
dg=$(printf 'c%.0s' {1..64})
export STUB_DIGEST="sha256:${dg}"
# shellcheck source=/dev/null
source "$reg"
failures=0
check() {
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi
}
status_of() { : > "$LOG"; "$@" >/dev/null 2>&1 && echo 0 || echo 1; }

touch "${root}/export/chart.tgz"
printf 'images/1\tghcr.io/kubemoot/agent-runtime:1.0.0-rc.1\nimages/2\tghcr.io/kubemoot/dashboard@sha256:%s\n' "$dg" > "${root}/export/images.tsv"
check "serve succeeds" "0" "$(status_of bash "$reg" serve "${root}/export")"
check "the registry listens on the port of REGISTRY, on every interface" "1" "$(grep -c '^crane registry serve --address 0.0.0.0:5001$' "$LOG")"
check "the chart is pushed over plain HTTP under charts/" "1" "$(grep -c "^helm push ${root}/export/chart.tgz oci://localhost:5001/kubemoot/charts --plain-http$" "$LOG")"
check "an image keeps its tag" "1" "$(grep -c "^crane push ${root}/export/images/1 localhost:5001/kubemoot/agent-runtime:1.0.0-rc.1$" "$LOG")"
check "a digest-only image gets a tag made from its digest" "1" "$(grep -c "^crane push ${root}/export/images/2 localhost:5001/kubemoot/dashboard:d-ccccc" "$LOG")"
check "a pinned digest is checked after the push" "1" "$(grep -c '^crane digest localhost:5001/kubemoot/dashboard:d-' "$LOG")"
bash "$reg" stop
check "stop ends the registry and removes the pid file" "no" "$([ -f "${root}/state/pid" ] && echo yes || echo no)"

check "a registry that holds another digest fails" "1" "$(STUB_DIGEST=sha256:$(printf 'd%.0s' {1..64}) status_of bash "$reg" serve "${root}/export")"
bash "$reg" stop
check "a failed push fails" "1" "$(PUSH_FAIL=1 status_of bash "$reg" serve "${root}/export")"
bash "$reg" stop
check "a directory with no export fails" "1" "$(status_of bash "$reg" serve "${root}/state")"

check "trust succeeds" "0" "$(status_of bash "$reg" trust kubemoot)"
check "every node gets the hosts file" "2" "$(grep -c '^docker exec -i kubemoot-.* tee /etc/containerd/certs.d/localhost:5001/hosts.toml$' "$LOG")"
check "each node pulls from its own gateway" "2" "$(grep -c '^\[host."http://172.18.0.1:5001"\]$' "$LOG")"
check "a node with no IPv4 gateway fails" "1" "$(STUB_GATEWAY='' status_of bash "$reg" trust kubemoot)"
check "the gateway of the kind network is where the nodes pull from" "yes" \
  "$(grep -q 'host."http://172.18.0.1:5001"' <<<"$(node_config localhost:5001 172.18.0.1:5001)" && echo yes || echo no)"
check "the hosts file keeps the name the chart uses as the server" "yes" \
  "$(grep -q '^server = "http://localhost:5001"' <<<"$(node_config localhost:5001 g:5001)" && echo yes || echo no)"
check "no cluster name is a usage error" "1" "$(status_of bash "$reg" trust)"
check "an unknown mode is a usage error" "64" "$(bash "$reg" nope >/dev/null 2>&1 && echo 0 || echo "$?")"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
