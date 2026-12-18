package v1alpha1

// AskedCrewRef names a crew the operator asks. Work is asked of a crew, never of one of its agents.
type AskedCrewRef struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace,omitempty"`
}

// ConsideringConfig defines the AI-based evaluation of servers.
type ConsideringConfig struct {
	Enabled bool          `json:"enabled"`
	CrewRef *AskedCrewRef `json:"crewRef,omitempty"`
}
