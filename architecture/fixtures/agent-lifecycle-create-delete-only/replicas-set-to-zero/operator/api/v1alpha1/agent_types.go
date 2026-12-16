package v1alpha1

type AgentSpec struct {
	Template bool `json:"template,omitempty"`

	Model string `json:"model,omitempty"`
}
