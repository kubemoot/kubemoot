package v1alpha1

type AgentSpec struct {
	Template bool `json:"template,omitempty"`

	Asleep bool `json:"asleep,omitempty"`
}
