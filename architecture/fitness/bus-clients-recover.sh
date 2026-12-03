#!/usr/bin/env bash
# Rule: bus-clients-recover
# ADL: ASSERT [bus-clients-recover] every NATS client reconnects forever and re-reads its creds on each reconnect: Go components dial through natsconn (Connect, or Options with RecoveryOptions) and never call nats.Connect on their own or set a finite MaxReconnects; natsconn sets MaxReconnects(-1) and IgnoreAuthErrorAbort and reads the creds file on every attempt (UserCredentials); Java components build their options through NatsConnectionSettings.configure, which sets maxReconnects(-1) and an AuthHandler that reads the creds file on every attempt (Nats.credentials)
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: a small script (grep and awk over the sources).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init bus-clients-recover "${1:-}"
natsconn=operator/pkg/natsconn/natsconn.go
settings=placement-core/src/main/java/ai/kubemoot/agent/nats/NatsConnectionSettings.java

# need <file> <literal> <why>: the file must hold the literal.
need() { grep -qF -- "$2" "$1" || arch_fail "$1 lacks $2: $3"; }

if [ ! -f "${natsconn}" ]; then arch_fail "${natsconn} is missing: the one place Go components get their NATS options"; else
  need "${natsconn}" 'nats.MaxReconnects(-1)' "a client must reconnect forever, never give up after N attempts"
  need "${natsconn}" 'nats.IgnoreAuthErrorAbort()' "a client that is refused twice closes for good, so it never sees the creds the operator re-mints"
  need "${natsconn}" 'nats.UserCredentials(' "the creds file must be read on every connect and reconnect, not once at start"
  connect="$(awk '/^func \(c Config\) Connect\(/ {p=1} p {print} p && /^}/ {exit}' "${natsconn}")"
  grep -qF 'RecoveryOptions()' <<<"${connect}" || arch_fail "${natsconn}: Connect does not apply RecoveryOptions, so no component that dials through it recovers"
fi

# A Go component dials through natsconn. A direct nats.Connect is allowed only in a test helper, or in a
# file that adds natsconn.RecoveryOptions() (the sidecar builds its own loop around Options).
helpers='^\./(operator/pkg/natsconn/|operator/pkg/prodbus/|operator/pkg/natsaccounts/natstest/|operator/cmd/bus-testserver/|operator/internal/coordchaos/|agent-sidecar/internal/bustest/|moot-store/cmd/moot-store-dev/)'
direct="$(arch_scan '(^|[^A-Za-z])nats\.Connect\(' "${helpers}" drop '*.go')"
while IFS= read -r line; do
  [ -n "${line}" ] || continue
  file="${line%%:*}"
  grep -qF 'RecoveryOptions()' "${file}" || arch_fail "dials NATS without natsconn (no reconnect forever, no fresh creds): ${line}"
done <<<"${direct}"

finite="$(arch_scan '(MaxReconnects\(|NoReconnect\()' "${helpers}" drop '*.go' | grep -vF 'MaxReconnects(-1)' || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "a Go client that does not reconnect forever: ${line}"
done <<<"${finite}"

if [ ! -f "${settings}" ]; then arch_fail "${settings} is missing: the one place Java components get their NATS options"; else
  need "${settings}" 'maxReconnects(-1)' "a client must reconnect forever"
  need "${settings}" 'Nats.credentials(' "an AuthHandler that reads the creds file on every attempt"
fi
cred="$(arch_scan '\.credentialPath\(' '' drop '*.java')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "a Java client with a creds path instead of the shared AuthHandler: ${line}"
done <<<"${cred}"
jfinite="$(arch_scan '(maxReconnects\(|noReconnect\()' '' drop '*.java' | grep -vF 'maxReconnects(-1)' || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "a Java client that does not reconnect forever: ${line}"
done <<<"${jfinite}"
# Every Java options builder goes through NatsConnectionSettings.configure.
builders="$(arch_scan 'new Options\.Builder\(' '' drop '*.java')"
while IFS= read -r line; do
  [ -n "${line}" ] || continue
  file="${line%%:*}"
  grep -qF 'NatsConnectionSettings' "${file}" || arch_fail "builds NATS options outside NatsConnectionSettings.configure: ${line}"
done <<<"${builders}"
arch_done
