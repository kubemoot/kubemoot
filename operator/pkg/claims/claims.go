/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package claims is the one switch of claims that point to their sources: the variable the
// operator sets on a crew's agents from spec.claims.sourced, and the reading of it. The agent
// runtime holds the same variable name in Java (ClaimsReading.CONFIG_KEY). The package imports no Kubernetes
// library, so the sidecar binary does not carry one.
package claims

// EnvSourced is the switch on an agent: the agent's contributions carry claims with their
// references, and the reviewers and the synthesis read them checked. The operator writes it, on a
// native agent and on the sidecar of a harness agent, only when the Crew sets spec.claims.sourced;
// when the Crew does not, the variable is absent and nothing about the agent changes.
const EnvSourced = "KUBEMOOT_CLAIMS_SOURCED"

// Enabled reports whether the switch is on. Only the exact value "true", which the operator
// writes, turns it on; empty, "false", "TRUE", "1" or any other text leaves it off.
func Enabled(getenv func(string) string) bool {
	return getenv(EnvSourced) == "true"
}
