package v1alpha1

// MCPCatalogSpec defines the desired state of MCPCatalog.
type MCPCatalogSpec struct {
	Type          string        `json:"type"`
	URL           string        `json:"url"`
	CrewRef       *AskedCrewRef `json:"crewRef,omitempty"`
	AgentEndpoint string        `json:"agentEndpoint,omitempty"`
}
