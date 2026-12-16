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

// AgentType defines the type of agent
type AgentType string

const (
	// AgentTypeChat is a conversational agent
	AgentTypeChat AgentType = "chat"
	// AgentTypeTask is a task-oriented agent
	AgentTypeTask AgentType = "task"
	// AgentTypeWorkflow is a workflow orchestration agent
	AgentTypeWorkflow AgentType = "workflow"
)

// RAGSourceRef references a RAGSource for knowledge retrieval
type RAGSourceRef struct {
	// Name is the RAGSource resource name
	// +kubebuilder:validation:Required
	Name string `json:"name"`

	// Priority determines the order of retrieval (higher = first)
	// +kubebuilder:default=0
	// +optional
	Priority int32 `json:"priority,omitempty"`

	// TopK is the number of results to retrieve from this source
	// +kubebuilder:default=5
	// +optional
	TopK int32 `json:"topK,omitempty"`

	// Threshold is the minimum similarity, from 0 to 1, a chunk needs to reach this
	// agent's prompt. The query service drops chunks that score lower, so a source
	// can return fewer than topK chunks or none. Unset (the default) sends no floor:
	// the agent receives its full topK however weakly the chunks match. Written as a
	// decimal string because Kubernetes API types avoid floating-point fields.
	// +kubebuilder:validation:Pattern=`^(0(\.[0-9]+)?|1(\.0+)?)?$`
	// +optional
	Threshold string `json:"threshold,omitempty"`
}

// DiscussRelevance configures the RelevanceFilter strategy used by the
// agent-runtime to decide whether an incoming discussion message is
// relevant to this agent. See RelevanceFilter in agent-runtime.
type DiscussRelevance struct {
	// Mode selects the relevance-decision strategy:
	//   - keyword: literal substring match against Agent.spec.discussKeywords
	//   - llm: call the triage model with a yes/no relevance prompt
	//   - keyword-then-llm: try keyword first (cheap), fall back to LLM
	// +kubebuilder:validation:Enum=keyword;llm;keyword-then-llm
	// +kubebuilder:default=keyword
	// +optional
	Mode string `json:"mode,omitempty"`

	// PromptHint is an optional extra sentence appended to the LLM
	// relevance prompt to bias the model toward this agent's domain.
	// Ignored when mode=keyword. When empty, the agent's triageSummary
	// is the sole role description in the prompt.
	// +optional
	PromptHint string `json:"promptHint,omitempty"`
}

// MCPServerRef references an MCPServer for tools
type MCPServerRef struct {
	// Name is the MCPServer resource name
	// +kubebuilder:validation:Required
	Name string `json:"name"`

	// Enabled tools from this server (empty = all enabled)
	// +optional
	EnabledTools []string `json:"enabledTools,omitempty"`

	// Disabled tools from this server
	// +optional
	DisabledTools []string `json:"disabledTools,omitempty"`
}

// MemoryConfig defines how the agent handles conversation memory
type MemoryConfig struct {
	// Type is the memory backend type (in-memory, postgres)
	// +kubebuilder:validation:Enum=in-memory;postgres
	// +kubebuilder:default=in-memory
	// +optional
	Type string `json:"type,omitempty"`

	// MaxMessages is the maximum number of messages to retain
	// +kubebuilder:default=100
	// +optional
	MaxMessages int32 `json:"maxMessages,omitempty"`

	// MaxTokens is the maximum context window to use for memory
	// +kubebuilder:default=4096
	// +optional
	MaxTokens int32 `json:"maxTokens,omitempty"`

	// TTLSeconds is how long to retain conversations (0 = forever)
	// +optional
	TTLSeconds int32 `json:"ttlSeconds,omitempty"`

	// Endpoint is the memory backend endpoint (for postgres)
	// +optional
	Endpoint string `json:"endpoint,omitempty"`

	// SecretRef references credentials for the memory backend
	// +optional
	SecretRef string `json:"secretRef,omitempty"`
}

// DeploymentConfig defines how the agent is deployed
type DeploymentConfig struct {
	// Replicas is the number of agent instances
	// +kubebuilder:default=1
	// +optional
	Replicas int32 `json:"replicas,omitempty"`

	// Image is the agent runtime image (uses default if not specified)
	// +optional
	Image string `json:"image,omitempty"`

	// Resources are the agent container's resource requirements. Each resource named here
	// replaces the same resource from KubemootConfig spec.defaults.agentResources and from
	// the operator's built-in default; resources not named keep that default. The defaults
	// and the merge rules are in docs/reference/agent.md (Resources).
	// +optional
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`

	// Env is additional environment variables
	// +optional
	Env []corev1.EnvVar `json:"env,omitempty"`

	// ServiceAccountName is the service account for the agent
	// +optional
	ServiceAccountName string `json:"serviceAccountName,omitempty"`

	// RuntimeClassName is the Kubernetes RuntimeClass the agent's pod runs under, for
	// example gvisor. Unset, the pod takes KubemootConfig spec.defaults.agentRuntimeClassName;
	// set to the empty string, the pod runs under the node's default runtime whatever the
	// realm default is. The named RuntimeClass and the runtime behind it (such as gVisor on
	// the nodes) are installed by the cluster owner; while the class does not exist the
	// operator holds the Deployment and reports RuntimeClassAvailable=False in status.conditions.
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^([a-z0-9]([-a-z0-9.]*[a-z0-9])?)?$`
	// +optional
	RuntimeClassName *string `json:"runtimeClassName,omitempty"`

	// Port is the HTTP port for the agent API
	// +kubebuilder:default=8080
	// +optional
	Port int32 `json:"port,omitempty"`
}

// RAGAutoDiscoverConfig configures automatic RAGSource discovery by keyword matching.
// When enabled, the agent controller lists all Ready RAGSources in the namespace,
// compares their status.topics against the agent's keywords, and auto-wires
// sources with sufficient overlap.
type RAGAutoDiscoverConfig struct {
	// Enabled controls whether auto-discovery is active
	// +kubebuilder:default=false
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// Keywords are domain keywords for matching against RAGSource topics
	// +optional
	Keywords []string `json:"keywords,omitempty"`

	// MinOverlap is the minimum number of matching keywords to auto-wire
	// +kubebuilder:default=3
	// +optional
	MinOverlap int32 `json:"minOverlap,omitempty"`

	// TopK is the default topK for auto-discovered sources
	// +kubebuilder:default=2
	// +optional
	TopK int32 `json:"topK,omitempty"`
}

// HarnessMode says how an agent's pod joins the table.
type HarnessMode string

const (
	// HarnessModeLegacy runs the agent runtime alone, with its own NATS and scheduling code.
	HarnessModeLegacy HarnessMode = "legacy"
	// HarnessModeSidecar runs the harness beside a Moot Mesh sidecar that owns the bus, the
	// model placement and the tool access.
	HarnessModeSidecar HarnessMode = "sidecar"
)

// HarnessSpec names the program that does an agent's reasoning and how it sits at the table.
// Without it the agent is a legacy agent-runtime pod, exactly as before.
type HarnessSpec struct {
	// Name is the harness's name, shown on the dashboard and on every signal it produces.
	// +optional
	Name string `json:"name,omitempty"`

	// Mode is legacy (the agent runtime alone) or sidecar (the harness beside a Moot Mesh
	// sidecar).
	// +kubebuilder:validation:Enum=legacy;sidecar
	// +kubebuilder:default=legacy
	// +optional
	Mode HarnessMode `json:"mode,omitempty"`

	// Image is the harness image, pinned by digest for anything not built by Kubemoot. In
	// sidecar mode it is required unless spec.deployment.image names the harness or the
	// harness is named goose, whose image comes from KubemootConfig spec.images.harnessGoose.
	// +optional
	Image string `json:"image,omitempty"`

	// Port is where the harness serves the turn (A2A) inside the pod. It must differ from
	// the sidecar's port, spec.deployment.port.
	// +kubebuilder:default=9000
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	// +optional
	Port int32 `json:"port,omitempty"`

	// Protocol is how the sidecar hands the harness a turn. Only a2a exists today; the field
	// lets a second protocol arrive without a break.
	// +kubebuilder:validation:Enum=a2a
	// +kubebuilder:default=a2a
	// +optional
	Protocol string `json:"protocol,omitempty"`

	// Profile is the Kubemoot turn profile the harness implements.
	// +kubebuilder:validation:Enum=v1
	// +kubebuilder:default=v1
	// +optional
	Profile string `json:"profile,omitempty"`

	// Concurrency is how many turns the harness runs at once. Above 1 the harness must send
	// the per-turn key on every model and tool call, so it is allowed in sidecar mode only.
	// +kubebuilder:default=1
	// +kubebuilder:validation:Minimum=1
	// +optional
	Concurrency int32 `json:"concurrency,omitempty"`

	// NativeTools says what the harness's own built-in tools may do: none (the default, only
	// the Moot Mesh tools remain), declared (built-ins the crew author reviewed) or all.
	// Anything but none is a deliberate choice and is shown on the dashboard.
	// +kubebuilder:validation:Enum=none;declared;all
	// +kubebuilder:default=none
	// +optional
	NativeTools string `json:"nativeTools,omitempty"`

	// Command overrides the harness image's entrypoint.
	// +optional
	Command []string `json:"command,omitempty"`

	// Args are the harness container's arguments.
	// +optional
	Args []string `json:"args,omitempty"`

	// Env is extra environment for the harness container.
	// +optional
	Env []corev1.EnvVar `json:"env,omitempty"`

	// Resources are the harness container's resource requirements. Each resource named here
	// replaces the same resource from KubemootConfig spec.defaults.agentResources and from
	// the built-in default for the harness (see spec.deployment.resources); resources not named
	// keep that default.
	// +optional
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`
}

// AgentSpec defines the desired state of Agent
// +kubebuilder:validation:XValidation:rule="!has(self.harness) || self.harness.mode != 'sidecar' || has(self.harness.image) || (has(self.harness.name) && self.harness.name == 'goose') || (has(self.deployment) && has(self.deployment.image))",message="harness.mode sidecar needs the harness image: set harness.image or deployment.image, or name the harness goose"
// +kubebuilder:validation:XValidation:rule="!has(self.harness) || !has(self.harness.concurrency) || self.harness.concurrency <= 1 || self.harness.mode == 'sidecar'",message="harness.concurrency above 1 needs harness.mode sidecar"
// +kubebuilder:validation:XValidation:rule="!has(self.harness) || !has(self.harness.nativeTools) || self.harness.nativeTools == 'none' || self.harness.mode == 'sidecar'",message="harness.nativeTools other than none needs harness.mode sidecar"
// +kubebuilder:validation:XValidation:rule="has(self.template) == has(oldSelf.template) && (!has(self.template) || self.template == oldSelf.template)",message="template is immutable: flipping a live agent into a template would stop its pod, and flipping a template into a live agent would start one no crew asked for"
type AgentSpec struct {
	// Template marks the Agent as a template a Moot may recruit from (spec.crews.pool.templates).
	// A template is dormant: it gets no Deployment, Service or pod, publishes no resume, counts
	// toward no crew's agents, and reports Template=True. It is selected by the labels it carries
	// and belongs to the Moot's namespace like any Agent. It cannot change after the Agent is made.
	// +kubebuilder:default=false
	// +optional
	Template bool `json:"template,omitempty"`

	// Asleep holds the Agent's workload at zero replicas: the Deployment stays and runs no pod, and the
	// Agent, its credentials, its memory and its record stay. Clearing it brings the workload back. A person
	// or the operator sets it from a state (a recruit whose conversation has no open thread), never from a
	// clock. The Agent reports phase Asleep and Ready false while it is set.
	// +optional
	Asleep bool `json:"asleep,omitempty"`

	// Type is the agent type (chat, task, workflow)
	// +kubebuilder:validation:Enum=chat;task;workflow
	// +kubebuilder:default=chat
	// +optional
	Type AgentType `json:"type,omitempty"`

	// Description is a human-readable description of the agent
	// +optional
	Description string `json:"description,omitempty"`

	// Capabilities is the open string set of capabilities this Agent provides
	// or requires. The Scheduler v2 matches these against Model labels
	// declared via Model.metadata.labels (e.g., "capability/tool-calling")
	// through the active CrewSchedulingPolicy.spec.rules[].require/prefer
	// selectors.
	//
	// Examples: "tool-calling", "reasoning", "kubernetes", "vision",
	// "embedding", "low-latency", "large-context".
	//
	// Replaces Models[] in v2 — see kubemoot/docs/scheduler-v2.md.
	// +optional
	Capabilities []string `json:"capabilities,omitempty"`

	// DiscussRole indicates how this agent participates in discussions.
	// Common values: "tooler" (full participant), "researcher"
	// (advisory inputs only, excluded from settle triggers), "coordinator"
	// (drives the phase state machine). Free-form string.
	// +optional
	DiscussRole string `json:"discussRole,omitempty"`

	// Work is the kind of work this agent does, in one word: gather (find
	// facts with tools), calculate (compute a value), fact-check (check the
	// workers' findings against the stored results and the live source),
	// answer (compose the reply) or triage (decide whether to take part). It
	// describes the agent's work, never a model; Kubemoot records it on every
	// model call so quality can be measured per kind of work. With no word,
	// the runtime derives one from the agent's discuss role: coordinator
	// answers, analyst fact-checks, anything else gathers. The old word for
	// fact-check, review, is still accepted for one release and reads as
	// fact-check; use fact-check.
	// +kubebuilder:validation:Enum=gather;calculate;fact-check;answer;triage;review
	// +optional
	Work string `json:"work,omitempty"`

	// PromptRefs is an ordered list of PromptModule names in the same
	// namespace. The operator resolves them and concatenates their content
	// into a `system.txt` file in the agent's policy ConfigMap. The
	// agent-runtime reads this at startup via KUBEMOOT_SYSTEM_PROMPT_FILE.
	// +optional
	PromptRefs []string `json:"promptRefs,omitempty"`

	// EnabledTools is the allow-list of MCP tools this agent may invoke.
	// When non-empty, the agent-runtime restricts tool calling to this set
	// (set as KUBEMOOT_ENABLED_TOOLS env var).
	// An entry is a tool name ("search") or a tool and its MCPServer ("server/search").
	// A tool is keyed by its server and name: a call goes only to the server the tool
	// came from. A bare name that two or more servers offer is ambiguous: the agent is
	// not given it and the ToolsResolved condition says which servers offer it, until
	// the entry names a server.
	// +kubebuilder:validation:items:Pattern=`^[^\s/]+(/[^\s/]+)?$`
	// +optional
	EnabledTools []string `json:"enabledTools,omitempty"`

	// DisabledTools is the deny-list of MCP tools this agent must not invoke. An entry
	// is a tool name (every server's tool of that name) or "server/tool" (that server's).
	// +kubebuilder:validation:items:Pattern=`^[^\s/]+(/[^\s/]+)?$`
	// +optional
	DisabledTools []string `json:"disabledTools,omitempty"`

	// Workspace declares what this agent may do with the discussion's workspace. Left out, the
	// crew's default applies; with none declared the agent behaves as it always has.
	// +optional
	Workspace *AgentWorkspace `json:"workspace,omitempty"`

	// DiscussKeywords are domain keywords used to gate this agent's
	// participation in a discussion (keyword fallback when the LLM
	// advisory is unavailable). Set as KUBEMOOT_DISCUSS_KEYWORDS env var.
	// +optional
	DiscussKeywords []string `json:"discussKeywords,omitempty"`

	// Domains are the subject areas this agent works in, for example
	// ["proxmox", "hypervisor"]. The coordinator convenes reviewing analysts by
	// matching their domains against the question's domains and the domains of
	// the toolers that gathered the data (see MootArchetype spec.review). Each
	// value is compared as lower-case alphanumeric words, so "Proxmox-VE" is
	// "proxmox" and "ve". An analyst that declares none reviews every discussion as a
	// generalist; a tooler that declares none gathers data without domain context.
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=63
	// +optional
	Domains []string `json:"domains,omitempty"`

	// DiscussRelevance configures how this agent's RelevanceFilter decides
	// whether an incoming discussion message is relevant. Default mode is
	// `keyword` (literal substring match against DiscussKeywords). Use
	// `llm` for agents whose intent surface is unbounded (e.g.,
	// scheduler-advisor matching arbitrary temporal phrasings); use
	// `keyword-then-llm` to keep the cheap keyword fast-path and only
	// invoke the LLM when keywords miss.
	// +optional
	DiscussRelevance *DiscussRelevance `json:"discussRelevance,omitempty"`

	// DiscussChannels are the NATS discussion channels this agent
	// subscribes to. Coordinator MUST list every channel it orchestrates
	// (e.g., kubernetes, observability, proxmox, general). Toolers
	// subscribe to channels matching their domain. Set as
	// KUBEMOOT_DISCUSS_CHANNELS env var. The agent-runtime's
	// DiscussionOrchestrator/DiscussionSubscriber requires this to be
	// non-empty in order to subscribe.
	// +optional
	DiscussChannels []string `json:"discussChannels,omitempty"`

	// TriageSummary is a one-line description of this agent's specialty,
	// emitted to the coordinator's triage prompt so it can decide whether
	// this agent should be invited into a discussion thread.
	// +optional
	TriageSummary string `json:"triageSummary,omitempty"`

	// Temperature for LLM inference, from 0 to 2. Unset by default: the
	// request carries no temperature and the model server applies the
	// model's own published setting (vLLM reads the model's
	// generation_config.json, Ollama its Modelfile). Set a value only when
	// the agent has a reason to override the model. Set as
	// KUBEMOOT_MODEL_TEMPERATURE env var.
	// +kubebuilder:validation:Pattern=`^((0|1)(\.[0-9]+)?|2(\.0+)?)?$`
	// +optional
	Temperature string `json:"temperature,omitempty"`

	// MaxTokens cap for LLM responses. Set as KUBEMOOT_MODEL_MAX_TOKENS.
	// +optional
	MaxTokens int32 `json:"maxTokens,omitempty"`

	// Think controls whether the model emits a reasoning chain before
	// answering (maps to ollama's request `think` flag, set as
	// KUBEMOOT_MODEL_THINK). Unset leaves the model/family default (qwen3
	// thinks by default). Set false for deterministic tool-calling agents
	// whose latency is dominated by an unneeded reasoning chain; true for
	// reasoning agents (analysts, coordinator). Behavior is declared here,
	// not special-cased in the runtime.
	// +optional
	Think *bool `json:"think,omitempty"`

	// RAGSources are the RAGSource references for knowledge retrieval
	// +optional
	RAGSources []RAGSourceRef `json:"ragSources,omitempty"`

	// RAGAutoDiscover configures automatic RAGSource discovery by keyword matching.
	// When enabled, RAGSources whose status.topics overlap with the agent's keywords
	// are automatically wired without explicit ragSources entries.
	// +optional
	RAGAutoDiscover *RAGAutoDiscoverConfig `json:"ragAutoDiscover,omitempty"`

	// MCPServers are the MCPServer references for tools
	// +optional
	MCPServers []MCPServerRef `json:"mcpServers,omitempty"`

	// Memory defines conversation memory configuration
	// +optional
	Memory *MemoryConfig `json:"memory,omitempty"`

	// Deployment defines how the agent is deployed
	// +optional
	Deployment *DeploymentConfig `json:"deployment,omitempty"`

	// Harness names the program that does this agent's reasoning and how the pod joins the
	// table. Absent means the agent runtime in legacy mode.
	// +optional
	Harness *HarnessSpec `json:"harness,omitempty"`

	// Egress declares extra destinations this agent may reach, for a harness that
	// browses or calls an API. When the operator generates network policies, an agent
	// that sets it is restricted to the message bus, the crew's tool gateway, its model
	// servers, its RAG sources, and the placement service, plus this list. An agent
	// without it is not restricted.
	// +optional
	Egress *EgressRules `json:"egress,omitempty"`
}

// DegradedPlacement is what an agent lacks and the models it runs on instead.
type DegradedPlacement struct {
	// Capabilities is the required capabilities no available model has.
	// +listType=atomic
	Capabilities []string `json:"capabilities"`
	// Models is the models the agent's phases run on.
	// +listType=atomic
	Models []string `json:"models"`
}

// AgentStatus defines the observed state of Agent
type AgentStatus struct {
	// Phase is the current phase: Running once the Deployment and Service are applied,
	// Unschedulable when no feasible Model exists, Pending while the RuntimeClass the pods
	// ask for does not exist, Error when the harness spec cannot be built.
	Phase string `json:"phase,omitempty"`

	// Ready indicates if the agent is ready to accept requests
	Ready bool `json:"ready,omitempty"`

	// Endpoint is the agent API endpoint
	Endpoint string `json:"endpoint,omitempty"`

	// AvailableReplicas is the number of running replicas
	AvailableReplicas int32 `json:"availableReplicas,omitempty"`

	// RAGSourceStatus summarizes the status of referenced RAG sources
	// +optional
	RAGSourceStatus []RAGSourceRefStatus `json:"ragSourceStatus,omitempty"`

	// AutoDiscoveredRAGSources lists RAGSources matched via auto-discovery
	// +optional
	AutoDiscoveredRAGSources []RAGSourceRefStatus `json:"autoDiscoveredRAGSources,omitempty"`

	// MCPServerStatus summarizes the status of referenced MCP servers
	// +optional
	MCPServerStatus []MCPServerRefStatus `json:"mcpServerStatus,omitempty"`

	// Message provides additional status information
	Message string `json:"message,omitempty"`

	// Degraded is set while the agent runs on a model that lacks a capability its crew's
	// scheduling rule requires, because no available model has it. It is information, not a
	// failure: the agent stays Running. It names what is missing and the models used, and
	// is absent while every requirement is met. See the ModelDegraded condition.
	// +optional
	Degraded *DegradedPlacement `json:"degraded,omitempty"`

	// Workspace is the workspace access the operator resolved and where it came from.
	// +optional
	Workspace *AgentWorkspaceStatus `json:"workspace,omitempty"`

	// Conditions represent the latest available observations
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// RAGSourceRefStatus tracks the status of a referenced RAGSource
type RAGSourceRefStatus struct {
	// Name is the RAGSource name
	Name string `json:"name"`
	// Ready indicates if the source is indexed and ready
	Ready bool `json:"ready"`
	// DocumentCount is the number of indexed documents
	DocumentCount int32 `json:"documentCount,omitempty"`
}

// MCPServerRefStatus tracks the status of a referenced MCPServer
type MCPServerRefStatus struct {
	// Name is the MCPServer name
	Name string `json:"name"`
	// Ready indicates if the server is available
	Ready bool `json:"ready"`
	// ToolCount is the number of available tools
	ToolCount int32 `json:"toolCount,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=agent
// +kubebuilder:printcolumn:name="Type",type=string,JSONPath=`.spec.type`
// +kubebuilder:printcolumn:name="Ready",type=boolean,JSONPath=`.status.ready`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Endpoint",type=string,JSONPath=`.status.endpoint`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Agent is the Schema for the agents API
// An Agent orchestrates AI models, knowledge sources, and tools
type Agent struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   AgentSpec   `json:"spec,omitempty"`
	Status AgentStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// AgentList contains a list of Agent
type AgentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Agent `json:"items"`
}

// LiveAgents are the agents that run: the list without its templates. A template is a dormant Agent that
// runs nothing, so it counts in no roster, account list or crew that is running work.
func LiveAgents(items []Agent) []Agent {
	live := make([]Agent, 0, len(items))
	for i := range items {
		if !items[i].Spec.Template {
			live = append(live, items[i])
		}
	}
	return live
}

func init() {
	registerTypes(&Agent{}, &AgentList{})
}
