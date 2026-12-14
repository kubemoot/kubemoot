package v1alpha1

type MootFormation struct {
	// Enabled lets the Moot form crews on its own. Off by default.
	// +kubebuilder:default=false
	// +optional
	Enabled bool `json:"enabled,omitempty"`
}

// EffectiveCrews is the policy in force: spec.crews with the built-in value in place of every unset
// field. It is the one place that turns "unset" into a value, so the operator, the placement writer
// and the docs read the same defaults. It never returns nil and is safe on a nil receiver, so a Moot
// with no pool, a Moot with crews: {} and no Moot at all get the same policy.
func (c *MootCrews) EffectiveCrews() EffectiveCrewsPolicy {
	e := EffectiveCrewsPolicy{MaxCrews: DefaultMaxCrews, MaxAgentsPerCrew: DefaultMaxAgentsPerCrew,
		MaxDepth: DefaultMaxDepth, BudgetWindow: DefaultBudgetWindow, Approval: FormationApprovalAsker}
	if c == nil {
		return e
	}
	if c.Pool != nil {
		e.Templates = c.Pool.Templates
	}
	if c.Formation != nil {
		e.FormationEnabled = c.Formation.Enabled
		if c.Formation.Approval != "" {
			e.Approval = c.Formation.Approval
		}
	}
	if c.Limits != nil {
		c.Limits.applyTo(&e)
	}
	return e
}
