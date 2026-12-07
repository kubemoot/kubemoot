/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ImageConfig defines the default container images for Kubemoot components
type ImageConfig struct {
	// Indexer is the default indexer image for RAGSource indexing jobs
	// +kubebuilder:default="ghcr.io/kubemoot/indexer:latest"
	// +optional
	Indexer string `json:"indexer,omitempty"`

	// QueryService is the default query service image for RAGSource
	// +kubebuilder:default="ghcr.io/kubemoot/query-service:latest"
	// +optional
	QueryService string `json:"queryService,omitempty"`

	// QueryServiceGo is the image of the Go query service: one Deployment per crew namespace
	// that serves every RAGSource of the namespace. It is used when queryService.engine is go.
	// The operator chart stamps it from the release; a floating tag would break version pinning.
	// +kubebuilder:default="ghcr.io/kubemoot/query-service-go:latest"
	// +optional
	QueryServiceGo string `json:"queryServiceGo,omitempty"`

	// AgentRuntime is the default agent runtime image for Agent deployments
	// +kubebuilder:default="ghcr.io/kubemoot/agent-runtime:latest"
	// +optional
	AgentRuntime string `json:"agentRuntime,omitempty"`

	// AgentSidecar is the Moot Mesh sidecar image the operator adds to the pod of an Agent
	// whose harness mode is sidecar. The chart stamps it from the release; a floating tag
	// would break version pinning.
	// +kubebuilder:default="ghcr.io/kubemoot/agent-sidecar:latest"
	// +optional
	AgentSidecar string `json:"agentSidecar,omitempty"`

	// HarnessGoose is the harness-goose image: the harness shim and the goose binary. An Agent
	// whose harness is named goose and sets no image of its own runs it. The chart stamps it
	// from the release; a floating tag would break version pinning.
	// +kubebuilder:default="ghcr.io/kubemoot/harness-goose:latest"
	// +optional
	HarnessGoose string `json:"harnessGoose,omitempty"`

	// McpGateway is the default MCP Gateway image
	// +kubebuilder:default="ghcr.io/kubemoot/mcp-gateway:latest"
	// +optional
	McpGateway string `json:"mcpGateway,omitempty"`

	// McpBridge is the default MCP bridge image for stdio-to-HTTP proxy injection
	// +kubebuilder:default="ghcr.io/kubemoot/mcp-bridge:latest"
	// +optional
	McpBridge string `json:"mcpBridge,omitempty"`

	// DiscussionGateway is the default Discussion Gateway image
	// +kubebuilder:default="ghcr.io/kubemoot/discussion-gateway:latest"
	// +optional
	DiscussionGateway string `json:"discussionGateway,omitempty"`

	// DoclingServe is the docling-serve image for document source RAGSource indexing
	// +kubebuilder:default="quay.io/docling-project/docling-serve-cpu:latest"
	// +optional
	DoclingServe string `json:"doclingServe,omitempty"`

	// FitnessRunner is the default fitness runner image for CrewFitness test jobs
	// +kubebuilder:default="ghcr.io/kubemoot/fitness-runner:latest"
	// +optional
	FitnessRunner string `json:"fitnessRunner,omitempty"`

	// WorkspaceAccess is the workspace-access image: the MCP server a crew runs
	// (WORKSPACE_MODE=mcp) to read the discussion's workspace when a tool result spills
	// over the inline limit. An MCPServer selects it with spec.kubemootImage
	// instead of naming an image. The operator chart stamps it from the release;
	// there is no default, because a floating tag would break version pinning.
	// +optional
	WorkspaceAccess string `json:"workspaceAccess,omitempty"`

	// ArtifactAccess is the old name of workspaceAccess. It is read only when
	// workspaceAccess is empty and is removed in the next release.
	// Deprecated: use workspaceAccess.
	// +optional
	ArtifactAccess string `json:"artifactAccess,omitempty"`
}

// VectorStoreSettings is how the operator reaches the installation's PostgreSQL.
type VectorStoreSettings struct {
	// Endpoint is host[:port][/database] of the PostgreSQL server, as the operator and
	// the pods in crew namespaces reach it (the port defaults to 5432, the database to
	// "vectors"). It holds no credentials.
	// +kubebuilder:validation:MinLength=1
	Endpoint string `json:"endpoint"`

	// AdminSecretRef names the Secret that holds the administrator login the operator
	// provisions schemas and roles with: keys username and password. Only the operator
	// reads it; crew namespaces get a role of their own. The namespace defaults to the
	// operator's.
	AdminSecretRef corev1.SecretReference `json:"adminSecretRef"`

	// SSLMode is the PostgreSQL sslmode every Kubemoot connection to the store uses, the
	// operator's as administrator and the pods' as their namespace's role. The default,
	// require, never sends a password over a plain connection; set disable only for a
	// store on a network you trust, and verify-full when the store's certificate is
	// signed by a CA the pods trust.
	// +kubebuilder:validation:Enum=disable;require;verify-ca;verify-full
	// +kubebuilder:default=require
	// +optional
	SSLMode string `json:"sslMode,omitempty"`
}

// DefaultConfig defines default configurations for Kubemoot components
type DefaultConfig struct {
	// ImagePullSecrets are the default image pull secrets for all operator-managed workloads
	// +optional
	ImagePullSecrets []corev1.LocalObjectReference `json:"imagePullSecrets,omitempty"`

	// EmbeddingModel is the default EmbeddingModel CR name referenced by RAGSources
	// +kubebuilder:default=nomic-embed
	// +optional
	EmbeddingModel string `json:"embeddingModel,omitempty"`

	// OTelCollectorEndpoint is the default OpenTelemetry collector endpoint for all agents
	// Agents use this as their tracing endpoint
	// +optional
	OTelCollectorEndpoint string `json:"otelCollectorEndpoint,omitempty"`

	// Scheduler configures the GPU-aware agent scheduler
	// +optional
	Scheduler *SchedulerConfig `json:"scheduler,omitempty"`

	// MaxIndexBuildsPerServer is the most RAGSource index builds that run at once against
	// one embedding server. Further builds wait in the Queued phase and start when a
	// build on that server finishes.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=2
	// +optional
	MaxIndexBuildsPerServer int32 `json:"maxIndexBuildsPerServer,omitempty"`

	// AgentResources is the default resource requirements for the agent container of every
	// Agent (the agent runtime, or the harness in sidecar mode). It is merged per resource
	// name over the operator's built-in default and under an Agent's own
	// spec.deployment.resources (legacy mode) or spec.harness.resources (sidecar mode).
	// +optional
	AgentResources *corev1.ResourceRequirements `json:"agentResources,omitempty"`

	// AgentRuntimeClassName is the default Kubernetes RuntimeClass for the pods of every
	// Agent, for example gvisor. Empty, the pods set no runtimeClassName and run under the
	// node's default runtime. An Agent's own spec.deployment.runtimeClassName wins, and an
	// explicit empty string there turns the default off for that Agent. The class and its
	// runtime are installed by the cluster owner; see concepts/isolation in the docs.
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^([a-z0-9]([-a-z0-9.]*[a-z0-9])?)?$`
	// +optional
	AgentRuntimeClassName string `json:"agentRuntimeClassName,omitempty"`
}

// SchedulerConfig configures the GPU-aware agent scheduling system
type SchedulerConfig struct {
	// Enabled turns on automatic agent scheduling. Default false.
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// Strategy is the scheduling strategy: "spread" (default) or "bin-pack"
	// +kubebuilder:validation:Enum=spread;bin-pack
	// +kubebuilder:default=spread
	// +optional
	Strategy string `json:"strategy,omitempty"`

	// ProbeIntervalSeconds is how often to probe servers for capacity. Default 30.
	// +kubebuilder:default=30
	// +optional
	ProbeIntervalSeconds int `json:"probeIntervalSeconds,omitempty"`

	// PrometheusEndpoint for DCGM metric queries
	// +optional
	PrometheusEndpoint string `json:"prometheusEndpoint,omitempty"`

	// PlacementPolicy is the realm default for how agents decide where each
	// model call runs: "algorithm" (the hand-written placement order),
	// "learned" (placement learned from observed performance), or "shadow"
	// (the algorithm places; the learned policy's choice is recorded beside
	// it). A crew's CrewSchedulingPolicy spec.placementPolicy overrides it.
	// Independent of Enabled.
	// +kubebuilder:validation:Enum=algorithm;learned;shadow
	// +kubebuilder:default=learned
	// +optional
	PlacementPolicy string `json:"placementPolicy,omitempty"`

	// PlacementService points agents at the placement service, which every install
	// runs. Agents call the service at its URL for each model call's placement and
	// its ticket; the chart always sets it.
	// +optional
	PlacementService *PlacementServiceConfig `json:"placementService,omitempty"`
}

// PlacementServiceConfig configures agent use of the placement service.
type PlacementServiceConfig struct {
	// Enabled makes agents call the placement service. The chart sets it true.
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// URL is the placement service base URL, for example
	// http://placement-service.kubemoot-system.svc:8080. Agents get no
	// service setting when it is empty.
	// +optional
	URL string `json:"url,omitempty"`
}

// MootConfig holds the install-wide defaults of Moots.
type MootConfig struct {
	// NamespacePattern is the pattern a Moot with no spec.namespacePattern of its own uses to
	// name its namespace: exactly one * stands for the Moot's name. The default, *, makes the
	// namespace the Moot's name.
	// +kubebuilder:default="*"
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:XValidation:rule="self.matches('^[a-z0-9*-]+$') && self.split('*').size() == 2",message="namespacePattern is lowercase letters, digits and hyphens with exactly one *"
	// +optional
	NamespacePattern string `json:"namespacePattern,omitempty"`
}

// KubemootConfigSpec defines the desired state of KubemootConfig
type KubemootConfigSpec struct {
	// Moot holds the install-wide defaults of Moots.
	// +kubebuilder:default={}
	// +optional
	Moot *MootConfig `json:"moot,omitempty"`

	// Images defines the default container images for Kubemoot components
	// +optional
	Images ImageConfig `json:"images,omitempty"`

	// Defaults defines default configurations for Kubemoot components
	// +optional
	Defaults DefaultConfig `json:"defaults,omitempty"`

	// VectorStore is the installation's vector store: one PostgreSQL with the pgvector
	// extension, which you bring. The operator gives every namespace that has RAGSources
	// or a gateway tool index its own schema and role in it and writes that role's Secret
	// in the namespace. A crew never names a store. Without it, RAGSources wait and tool
	// indexing is off.
	// +optional
	VectorStore *VectorStoreSettings `json:"vectorStore,omitempty"`

	// Artifacts is the old home of the workspace settings. Its queryEngine is read only when
	// workspace.queryEngine is empty, and the field is removed in the next release.
	// Deprecated: use workspace.
	// +optional
	Artifacts ArtifactsConfig `json:"artifacts,omitempty"`

	// Workspace configures the discussion workspace cluster-wide.
	// +optional
	Workspace *WorkspaceConfig `json:"workspace,omitempty"`

	// Coordinator configures the crew coordinators. The log and resume are on when this is
	// left out.
	// +kubebuilder:default={}
	// +optional
	Coordinator *CoordinatorConfig `json:"coordinator,omitempty"`

	// QueryService chooses the engine behind the RAG query services. Go, the default, runs
	// one Deployment per namespace that serves every RAGSource of the namespace; python runs one
	// pod per RAGSource and stays selectable for one more release.
	// +optional
	QueryService *QueryServiceSettings `json:"queryService,omitempty"`

	// Fitness holds the cluster-wide defaults of fitness runs.
	// +optional
	Fitness *FitnessConfig `json:"fitness,omitempty"`

	// TimeScale is the factor every test time gate is multiplied by, a decimal string
	// such as "2". Test time gates are written for a reference platform (a 24 GB and a
	// 32 GB consumer accelerator); set it above 1 on a cluster with less accelerator
	// capacity, below 1 on one with more. The fitness runner reads it as the cluster
	// default (spec.fitness.timeScale overrides it for fitness, a suite's or a run's own
	// spec.timeScale overrides both) and the integration tests scale their answer waits
	// by it. Internal safety timeouts of the operator and runtime are not scaled.
	//
	// "auto" derives the scale from what the cluster measured: spec.timeScaleReference
	// over the median generation speed of the models the catalog serves, kept within the
	// bounds a scale may have. The operator publishes the value it derived in
	// status.effectiveTimeScale, and every reader (the fitness controllers and the shell
	// test scripts) uses that one value. With no measured speed the scale is 1.
	// +kubebuilder:default="1"
	// +kubebuilder:validation:MaxLength=16
	// +kubebuilder:validation:Pattern=`^(auto|0*[1-9][0-9]*(\.[0-9]+)?|0+\.[0-9]{0,2}[1-9][0-9]*)$`
	// +optional
	TimeScale string `json:"timeScale,omitempty"`

	// TimeScaleReference is the generation speed, in tokens per second, that a time scale
	// of 1 stands for, used when a time scale is "auto". The default, 78, is the median of
	// the generation speeds calibration recorded for the three models the reference platform
	// serves (an RTX 5090 with 32 GB and an RTX 4090 with 24 GB): 25, 78 and 100 tokens per
	// second. A cluster whose models generate at half this speed gets a scale of 2.
	// +kubebuilder:default=78
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100000
	// +optional
	TimeScaleReference int32 `json:"timeScaleReference,omitempty"`
}

// FitnessConfig holds the cluster-wide defaults of fitness runs.
type FitnessConfig struct {
	// TimeScale is the default time scale of a fitness run: the factor every
	// time gate of a scenario (MAX_DURATION and each "within N seconds") is
	// multiplied by, a decimal string such as "2.5". A suite's or a run's own
	// spec.timeScale wins. Unset means the cluster-wide spec.timeScale, which is
	// "1" (the limits as the scenario declares them) unless set. Set it above 1 on
	// a cluster with slow accelerators, below 1 on a fast one, so the same
	// scenarios test fairly on either.
	// +kubebuilder:validation:MaxLength=16
	// +kubebuilder:validation:Pattern=`^(auto|0*[1-9][0-9]*(\.[0-9]+)?|0+\.[0-9]{0,2}[1-9][0-9]*)$`
	// +optional
	TimeScale string `json:"timeScale,omitempty"`
}

// QueryServiceEngine names the implementation that answers RAGSource similarity searches.
// +kubebuilder:validation:Enum=python;go
type QueryServiceEngine string

const (
	// QueryServiceEnginePython runs the Python query service, one Deployment and Service per
	// RAGSource.
	QueryServiceEnginePython QueryServiceEngine = "python"
	// QueryServiceEngineGo runs the Go query service, one Deployment and Service per namespace
	// that serves every RAGSource of the namespace from a registry ConfigMap.
	QueryServiceEngineGo QueryServiceEngine = "go"
)

// QueryServiceSettings configures the RAG query services cluster-wide.
type QueryServiceSettings struct {
	// Engine is the query service implementation: go (the default, also when unset) or python (kept for one more release).
	// Changing it moves every RAGSource to the other engine: the operator creates the new
	// Deployments, points each RAGSource's status.queryEndpoint at them, and removes the old ones.
	// +optional
	Engine QueryServiceEngine `json:"engine,omitempty"`
}

// CoordinatorConfig configures the crew coordinators.
type CoordinatorConfig struct {
	// EventLog makes every coordinator write each decision it makes about a thread to the
	// KUBEMOOT_COORDINATOR stream before it acts on the decision, and check the log against
	// the thread's live state when the thread closes. Default true, also when unset. The
	// operator sets KUBEMOOT_COORDINATOR_EVENT_LOG on the coordinator Agents when it is on; an
	// Agent that sets the variable itself in spec.deployment.env keeps its own value. It is a
	// pointer so that an explicit false survives serialization and is not read as unset.
	// +kubebuilder:default=true
	// +optional
	EventLog *bool `json:"eventLog,omitempty"`

	// Resume makes a restarted coordinator pick up the threads it had in flight: it rebuilds
	// each from its decision log, reads the messages that arrived while it was down, and
	// carries on from the last decision. Requires EventLog: with EventLog false, set Resume
	// false too. Default true, also when unset. The operator sets KUBEMOOT_COORDINATOR_RESUME on
	// the coordinator Agents when it is on; an Agent that sets the variable itself in
	// spec.deployment.env keeps its own value. It is a pointer so that an explicit false
	// survives serialization and is not read as unset.
	// +kubebuilder:default=true
	// +optional
	Resume *bool `json:"resume,omitempty"`

	// ResumeMaxAge is how old a thread's last logged event may be for a restarted coordinator
	// to resume it, as a Go duration such as 30m or 1h30m. An older thread is closed, not
	// resumed. 0 or empty turns the limit off. The operator sets
	// KUBEMOOT_COORDINATOR_RESUME_MAX_AGE on the coordinator Agents when Resume is on; an Agent
	// that sets the variable itself in spec.deployment.env keeps its own value.
	// +optional
	// +kubebuilder:validation:Pattern=`^(|0|([0-9]+(\.[0-9]+)?(ns|us|ms|s|m|h))+)$`
	ResumeMaxAge string `json:"resumeMaxAge,omitempty"`

	// Lease lets more than one coordinator replica run. Each replica takes a lease on the
	// threads it owns (a key in the kubemoot_coordinator_leases KV bucket), renews it while the
	// thread is open and gives it up at close; a thread whose owner stopped renewing is taken
	// over by another replica through resume. The coordinator Agents may then run more than one
	// replica and roll with RollingUpdate instead of Recreate. Requires EventLog and Resume.
	// Default false (opt in), also when unset. The operator sets KUBEMOOT_COORDINATOR_LEASE on
	// the coordinator Agents; an
	// Agent that sets the variable itself in spec.deployment.env keeps its own value.
	// +optional
	Lease bool `json:"lease,omitempty"`
}

// WorkspaceQueryEngine names the engine behind the workspace-access workspace_query tool.
// +kubebuilder:validation:Enum=none;sqlite;duckdb
type WorkspaceQueryEngine string

const (
	// WorkspaceQueryEngineNone offers no query tool; workspace-access offers no workspace_query.
	WorkspaceQueryEngineNone WorkspaceQueryEngine = "none"
	// WorkspaceQueryEngineSQLite runs read-only SQL over the workspace with SQLite inside the
	// workspace-access process. It needs nothing added to the image.
	WorkspaceQueryEngineSQLite WorkspaceQueryEngine = "sqlite"
	// WorkspaceQueryEngineDuckDB runs read-only SQL over the workspace with DuckDB. The
	// workspace-access image must carry the duckdb program.
	WorkspaceQueryEngineDuckDB WorkspaceQueryEngine = "duckdb"
)

// ArtifactsConfig is the old home of the workspace settings.
// Deprecated: use WorkspaceConfig.
type ArtifactsConfig struct {
	// QueryEngine is the old name of workspace.queryEngine.
	// Deprecated: use workspace.queryEngine.
	// +optional
	QueryEngine WorkspaceQueryEngine `json:"queryEngine,omitempty"`
}

// KubemootConfigStatus defines the observed state of KubemootConfig
type KubemootConfigStatus struct {
	// Ready indicates if the configuration has been successfully applied
	Ready bool `json:"ready,omitempty"`

	// LastUpdated is the timestamp of the last configuration update
	// +optional
	LastUpdated *metav1.Time `json:"lastUpdated,omitempty"`

	// Message provides additional status information
	Message string `json:"message,omitempty"`

	// Release is the Kubemoot release this cluster runs: the version of the operator
	// chart, which the operator learns from what the chart build stamped. Empty until
	// an operator that reports it has reconciled this object.
	// +optional
	Release string `json:"release,omitempty"`

	// EffectiveTimeScale is the time scale in force cluster-wide: spec.timeScale, or the
	// scale derived from measured generation speeds when that is "auto". The fitness
	// controllers and the shell test scripts read this one value instead of deriving it
	// again.
	// +optional
	EffectiveTimeScale string `json:"effectiveTimeScale,omitempty"`

	// AutoTimeScale is the scale "auto" resolves to now, whether spec.timeScale or a
	// fitness override asks for it. Empty until the operator has derived it.
	// +optional
	AutoTimeScale string `json:"autoTimeScale,omitempty"`

	// TimeScaleNote says what the derived scale rests on when that is more than the
	// measured speeds: no model has a measured speed yet (the scale is then 1), or the
	// derived value was held to the bounds a scale may have.
	// +optional
	TimeScaleNote string `json:"timeScaleNote,omitempty"`

	// Conditions represent the latest available observations
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=wc
// +kubebuilder:printcolumn:name="Indexer",type=string,JSONPath=`.spec.images.indexer`,priority=1
// +kubebuilder:printcolumn:name="QueryService",type=string,JSONPath=`.spec.images.queryService`,priority=1
// +kubebuilder:printcolumn:name="AgentRuntime",type=string,JSONPath=`.spec.images.agentRuntime`,priority=1
// +kubebuilder:printcolumn:name="Release",type=string,JSONPath=`.status.release`
// +kubebuilder:printcolumn:name="Ready",type=boolean,JSONPath=`.status.ready`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// KubemootConfig is the Schema for the kubemootconfigs API
// KubemootConfig is a cluster-scoped singleton that centralizes default images
// and configuration for all Kubemoot components. It eliminates hardcoded image
// versions in operator source code and enables GitOps-friendly version management.
type KubemootConfig struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   KubemootConfigSpec   `json:"spec,omitempty"`
	Status KubemootConfigStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// KubemootConfigList contains a list of KubemootConfig
type KubemootConfigList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []KubemootConfig `json:"items"`
}

func init() {
	registerTypes(&KubemootConfig{}, &KubemootConfigList{})
}
