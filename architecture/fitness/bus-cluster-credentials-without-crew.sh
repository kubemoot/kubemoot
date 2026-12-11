#!/usr/bin/env bash
# Rule: bus-cluster-credentials-without-crew
# ADL: ASSERT [bus-cluster-credentials-without-crew] a fresh install with no crew and no Moot has the KUBEMOOT account and every cluster component's credentials as soon as the trust Secret exists: a controller of its own, triggered by that Secret and registered with the manager, makes them, and the tests that prove it pass
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the operator source, and go test of the tests that prove the rule.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init bus-cluster-credentials-without-crew "${1:-}"
ctl=operator/internal/controller/bus_cluster_controller.go
tests=operator/internal/controller/bus_cluster_controller_test.go
main=operator/cmd/main.go
grep -q 'func (r \*ClusterBusReconciler) Reconcile(' "${ctl}" 2>/dev/null ||
  arch_fail "${ctl} no longer defines the ClusterBusReconciler that makes the cluster account without a crew"
grep -qF 'builder.WithPredicates(trustSecretOnly(' "${ctl}" 2>/dev/null ||
  arch_fail "${ctl} does not wire the trust Secret predicate into the controller's watch"
grep -qF 'o.GetName() == busacct.TrustSecret' "${ctl}" 2>/dev/null ||
  arch_fail "${ctl} no longer compares the watched Secret's name with busacct.TrustSecret"
grep -qF 'controller.ClusterBusReconciler{' "${main}" 2>/dev/null ||
  arch_fail "${main} does not register the ClusterBusReconciler with the manager"
names="TestTheClusterAccountAndCredentialsExistWithNoCrew TestTheClusterAccountWaitsForTheTrustSecret TestOnlyTheTrustSecretTriggersTheClusterAccount TestDeletingTheOnlyCrewLeavesTheClusterAccount"
for t in ${names}; do
  grep -q "func ${t}(" "${tests}" 2>/dev/null || arch_fail "${tests} no longer holds ${t}"
done
if [ "${FAILURES}" -eq 0 ]; then
  # Not -short: the tests start a NATS server and are skipped in the short tier.
  (cd operator && go test -count=1 -run "^($(tr ' ' '|' <<<"${names}"))\$" ./internal/controller/ >&2) ||
    arch_fail "the cluster account tests do not pass"
fi
arch_done
