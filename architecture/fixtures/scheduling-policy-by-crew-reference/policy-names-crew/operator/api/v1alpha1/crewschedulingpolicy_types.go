package v1alpha1

// CrewSchedulingPolicySpec names no crew: a Crew names its policy in spec.schedulingPolicyRef.
type CrewSchedulingPolicySpec struct {
	CrewRef         string            `json:"crewRef"`
	Rules           []SchedulingRule  `json:"rules"`
	QualityBias     map[string]string `json:"qualityBias,omitempty"`
	PlacementPolicy string            `json:"placementPolicy,omitempty"`
}
