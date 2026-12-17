package v1alpha1

// CrewSchedulingPolicySpec names the crew the policy applies to.
type CrewSchedulingPolicySpec struct {
	// CrewRef is the name of the Crew this policy applies to.
	CrewRef string `json:"crewRef"`
}
