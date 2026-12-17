package bus

func annotate(md map[string]any, out Outcome, claimsSourced bool) {
	evidence := out.Evidence
	if !claimsSourced {
		evidence = a2a.WithoutClaims(evidence)
	}
	md["evidence"] = evidence
}
