// Kubemoot CRD TypeScript types based on kubemoot.ai/v1alpha1

export interface Condition {
	type: string;
	status: 'True' | 'False' | 'Unknown';
	reason: string;
	message: string;
	lastTransitionTime: string;
	observedGeneration?: number;
}

// ModelServer types
export interface ModelServer {
	apiVersion: string;
	kind: 'ModelServer';
	metadata: K8sMetadata;
	spec: ModelServerSpec;
	status?: ModelServerStatus;
}

export interface ModelServerSpec {
	type: 'ollama' | 'vllm';
	endpoint?: string;
	/** The Service the server answers on, when the operator was pointed at one instead of an endpoint. */
	serviceRef?: { name: string; namespace?: string };
	secretRef?: string;
	scheduling?: {
		weight?: number;
	};
}

export interface ModelServerLoadedModel {
	name: string;
	size?: number;
	/** Accelerator memory this model holds, in bytes. */
	acceleratorMemory?: number;
	/** Deprecated old name of acceleratorMemory; removed in the release after this one. */
	sizeVram?: number;
	expiresAt?: string;
}

export interface ModelServerCapacity {
	availableModels?: { name: string; sizeBytes?: number }[];
	loadedModels?: ModelServerLoadedModel[];
	maxParallel?: number;
	acceleratorMemoryUsedMiB?: number;
	acceleratorMemoryTotalMiB?: number;
	acceleratorModel?: string;
	/** Deprecated old names of the three fields above; removed in the release after this one. */
	vramUsedMiB?: number;
	vramTotalMiB?: number;
	gpuModel?: string;
	nodeName?: string;
	lastProbed?: string;
}

/** What calibration measured for one model on a server; speeds are tokens per second. */
export interface ModelCalibration {
	model: string;
	fits: boolean;
	reason?: string;
	/** Measured (the default), Skipped (calibration does not apply), or Failed. */
	status?: string;
	loadMs?: number;
	residentMiB?: number;
	contextLength?: number;
	promptTokensPerSecond?: number;
	generateTokensPerSecond?: number;
	parallelRequests?: number;
	parallelGenerateTokensPerSecond?: number;
	calibratedAt?: string;
}

/** The outcome of calibrating a ModelServer (status.calibration). */
export interface ServerCalibration {
	/** Calibrating, Calibrated, Waiting, or Failed. */
	phase?: string;
	message?: string;
	/** What a Waiting calibration waits for beyond an idle server, such as WaitingForBus. */
	reason?: string;
	engineVersion?: string;
	resetToken?: string;
	completedAt?: string;
	updatedAt?: string;
	models?: ModelCalibration[];
}

/** One model in a ModelServer's catalog (status.models), the models crews select by label. */
export interface CatalogModel {
	name: string;
	/** Whether the server has the model available right now. */
	present?: boolean;
	size?: string;
	contextLength?: number;
	parameterCount?: number;
	capabilities?: string[];
	labels?: Record<string, string>;
	source?: string;
	/** How the model is served; absent when nothing declares it. */
	serving?: ModelServing;
}

/** One reading of an engine's own metrics. A figure the engine did not report is absent, never 0. */
export interface EngineHealth {
	requestsRunning?: number;
	requestsWaiting?: number;
	kvCacheUsagePercent?: number;
	/** Averaged between this reading and the one before it. */
	generationTokensPerSecond?: number;
	observedAt?: string;
	/** Set when the metrics could not be read; the figures are then absent. */
	unknownSince?: string;
	/** Why there are no figures, when the engine reports none. */
	message?: string;
}

export interface ModelServerStatus {
	models?: CatalogModel[];
	ready?: boolean;
	phase?: string;
	message?: string;
	conditions?: Condition[];
	capacity?: ModelServerCapacity;
	calibration?: ServerCalibration;
	health?: EngineHealth;
	serverInfo?: {
		version?: string;
		lastChecked?: string;
		rateLimits?: {
			requestsPerMinute?: number;
			tokensPerMinute?: number;
			requestsRemaining?: number;
		};
	};
}

// Model types
export interface Model {
	apiVersion: string;
	kind: 'Model';
	metadata: K8sMetadata;
	spec: ModelSpec;
	status?: ModelStatus;
}

/** How a model's weights are quantized: the method and the bits per weight. */
export interface QuantizationScheme {
	method: 'awq' | 'gptq' | 'fp8' | 'int4' | 'int8' | 'gguf' | 'none';
	bits?: number;
}

/** The precision of a model's key-value cache, named by capability. */
export type KVCachePrecision = 'auto' | 'fp16' | 'bf16' | 'fp8';

/** How a model is served, as a Model or the kubemoot-vllm chart declares it. */
export interface ModelServing {
	maxConcurrentSequences?: number;
	kvCachePrecision?: KVCachePrecision;
	quantization?: QuantizationScheme;
}

export interface ModelSpec {
	serverRef: string;
	model: string;
	quantization?: string;
	quantizationScheme?: QuantizationScheme;
	maxConcurrentSequences?: number;
	kvCachePrecision?: KVCachePrecision;
	contextLength?: number;
}

export interface ModelStatus {
	ready?: boolean;
	state?: 'Pending' | 'Pulling' | 'Available' | 'Loaded' | 'Error';
	message?: string;
	endpoint?: string;
	conditions?: Condition[];
	modelInfo?: {
		size?: string;
		digest?: string;
		family?: string;
		format?: string;
		parameters?: string;
		quantization?: string;
		contextLength?: number;
		modifiedAt?: string;
	};
}

// EmbeddingModel types
export interface EmbeddingModel {
	apiVersion: string;
	kind: 'EmbeddingModel';
	metadata: K8sMetadata;
	spec: EmbeddingModelSpec;
	status?: EmbeddingModelStatus;
}

export interface EmbeddingModelSpec {
	/** Optional: left out, the operator binds a server that has the model (status.boundServer). */
	serverRef?: string;
	model: string;
	dimensions?: number;
}

export interface EmbeddingModelStatus {
	ready?: boolean;
	state?: 'Pending' | 'Pulling' | 'Available' | 'Loaded' | 'Error';
	message?: string;
	boundServer?: string;
	endpoint?: string;
	conditions?: Condition[];
	modelInfo?: {
		dimensions?: number;
		size?: string;
		digest?: string;
	};
}

// MCPServer types
export interface MCPServer {
	apiVersion: string;
	kind: 'MCPServer';
	metadata: K8sMetadata;
	spec: MCPServerSpec;
	status?: MCPServerStatus;
}

export interface MCPServerSpec {
	/** What the server is for, in a sentence or two, for people. */
	description?: string;
	image?: string;
	externalEndpoint?: string;
	transport?: 'http' | 'sse' | 'stdio';
	port?: number;
	replicas?: number;
	args?: string[];
	command?: string[];
	env?: EnvVar[];
	secretRef?: string;
	serviceAccountName?: string;
	capabilities?: string[];
	healthPath?: string;
	readinessPath?: string;
	resources?: ResourceRequirements;
	registry?: {
		enabled?: boolean;
		categories?: string[];
		authSecretRef?: string;
	};
}

export interface MCPServerStatus {
	ready?: boolean;
	phase?: string;
	message?: string;
	endpoint?: string;
	replicas?: number;
	availableReplicas?: number;
	conditions?: Condition[];
	tools?: MCPTool[];
	capabilities?: string[];
	discoverable?: boolean;
	registeredWith?: RegistryStatus[];
}

export interface MCPTool {
	name: string;
	description?: string;
}

export interface RegistryStatus {
	gatewayName: string;
	gatewayNamespace: string;
	registered: boolean;
	lastRegistration?: string;
	error?: string;
}

// MCPGateway types
export interface MCPGateway {
	apiVersion: string;
	kind: 'MCPGateway';
	metadata: K8sMetadata;
	spec: MCPGatewaySpec;
	status?: MCPGatewayStatus;
}

export interface MCPGatewaySpec {
	implementation?: 'kubemoot' | 'custom';
	port?: number;
	replicas?: number;
	mcpServerSelector?: {
		matchLabels?: Record<string, string>;
		matchExpressions?: LabelSelectorRequirement[];
	};
	resources?: ResourceRequirements;
}

export interface MCPGatewayStatus {
	ready?: boolean;
	phase?: string;
	message?: string;
	endpoint?: string;
	adminEndpoint?: string;
	conditions?: Condition[];
	registeredServers?: RegisteredServer[];
}

export interface RegisteredServer {
	name: string;
	namespace: string;
	endpoint: string;
	toolCount?: number;
	ready: boolean;
}

// RAGSource types
export interface RAGSource {
	apiVersion: string;
	kind: 'RAGSource';
	metadata: K8sMetadata;
	spec: RAGSourceSpec;
	status?: RAGSourceStatus;
}

export interface RAGSourceSpec {
	embeddingModelRef: string;
	source: {
		type: 'git' | 'web' | 's3';
		gitUrl?: string;
		branch?: string;
		paths?: string[];
		webUrl?: string;
		s3Bucket?: string;
		s3Prefix?: string;
	};
	chunking?: {
		chunkSize?: number;
		chunkOverlap?: number;
	};
	schedule?: string;
}

export interface RAGSourceStatus {
	ready?: boolean;
	phase?: string;
	message?: string;
	queryEndpoint?: string;
	conditions?: Condition[];
	// The index readers use: the namespace's schema and the collection in it.
	index?: { schema?: string; collection?: string };
	indexStatus?: {
		documentCount?: number;
		chunkCount?: number;
		lastIndexed?: string;
		indexDuration?: string;
	};
}

// Agent types
export interface Agent {
	apiVersion: string;
	kind: 'Agent';
	metadata: K8sMetadata;
	spec: AgentSpec;
	status?: AgentStatus;
}

export interface AgentSpec {
	type?: 'chat' | 'task' | 'workflow';
	description?: string;
	models: ModelRef[];
	mcpServers?: MCPServerRef[];
	ragSources?: RAGSourceRef[];
	prompt?: {
		system?: string;
		systemConfigMapRef?: { name: string };
		systemConfigMapKey?: string;
		variables?: Record<string, string>;
	};
	inference?: {
		temperature?: string;
		topP?: string;
		topK?: number;
		maxTokens?: number;
		stopSequences?: string[];
	};
	memory?: {
		type?: 'in-memory' | 'postgres';
		endpoint?: string;
		secretRef?: string;
		maxMessages?: number;
		maxTokens?: number;
		ttlSeconds?: number;
	};
	/** @deprecated Use inline guardrails, a2a, and prompt fields instead */
	policyRef?: string;
	guardrails?: {
		readBeforeWrite?: boolean;
		confirmDestructive?: boolean;
		allowedNamespaces?: string[];
		deniedResources?: string[];
		maxToolCallsPerTurn?: number;
		maxTokensPerRequest?: number;
		auditLog?: boolean;
	};
	a2a?: {
		enabled?: boolean;
		role?: 'coordinator' | 'specialist' | 'peer';
		skills?: Array<{ id: string; name?: string; description?: string }>;
		subscribeChannels?: string[];
		maxInferencesPerMinute?: number;
		discussionTimeoutSeconds?: number;
	};
	deployment?: {
		replicas?: number;
		port?: number;
		image?: string;
		serviceAccountName?: string;
		resources?: ResourceRequirements;
		env?: EnvVar[];
	};
}

export interface AgentStatus {
	ready?: boolean;
	phase?: string;
	message?: string;
	endpoint?: string;
	availableReplicas?: number;
	conditions?: Condition[];
	modelStatus?: ModelRefStatus[];
	mcpServerStatus?: MCPServerRefStatus[];
	ragSourceStatus?: RAGSourceRefStatus[];
	/** Set while the agent runs on a model lacking a capability its crew requires (ModelDegraded). */
	degraded?: { capabilities: string[]; models: string[] };
}

export interface ModelRef {
	name: string;
	role?: 'primary' | 'fallback';
}

export interface MCPServerRef {
	name: string;
	enabledTools?: string[];
	disabledTools?: string[];
}

export interface RAGSourceRef {
	name: string;
	topK?: number;
	threshold?: string;
	priority?: number;
}

export interface ModelRefStatus {
	name: string;
	ready: boolean;
}

export interface MCPServerRefStatus {
	name: string;
	ready: boolean;
	toolCount?: number;
}

export interface RAGSourceRefStatus {
	name: string;
	ready: boolean;
	documentCount?: number;
}

// MCPQualityPolicy types
export interface MCPQualityPolicy {
	apiVersion: string;
	kind: 'MCPQualityPolicy';
	metadata: K8sMetadata;
	spec: MCPQualityPolicySpec;
	status?: MCPQualityPolicyStatus;
}

export interface MCPQualityPolicySpec {
	allowing?: AllowingEntry[];
	blocking?: BlockingEntry[];
	considering?: ConsideringConfig;
}

export interface AllowingEntry {
	name?: string;
	author?: string;
}

export interface BlockingEntry {
	name?: StringMatcher;
	author?: StringMatcher;
	version?: string;
	reason?: string;
}

export interface StringMatcher {
	type?: 'exact' | 'glob' | 'regex';
	value: string;
	negate?: boolean;
}

export interface AskedCrewRef {
	name: string;
	namespace?: string;
}

export interface ConsideringConfig {
	enabled: boolean;
	crewRef?: AskedCrewRef;
	fallbackAction?: 'allow' | 'deny';
	confidenceThreshold?: string;
	timeoutSeconds?: number;
	criteria?: string;
	criteriaFromConfigMap?: {
		name: string;
		key: string;
	};
}

export interface MCPQualityPolicyStatus {
	conditions?: Condition[];
	serversEvaluated?: number;
	serversAllowed?: number;
	serversBlocked?: number;
	lastEvaluated?: string;
}

// MCPCatalog types
export interface MCPCatalog {
	apiVersion: string;
	kind: 'MCPCatalog';
	metadata: K8sMetadata;
	spec: MCPCatalogSpec;
	status?: MCPCatalogStatus;
}

export interface MCPCatalogSpec {
	type: 'official-registry' | 'smithery' | 'glama' | 'docker' | 'npm' | 'agent';
	url: string;
	syncInterval?: string;
	maxServers?: number;
	queries?: string[];
	qualityPolicyRef?: string;
	crewRef?: AskedCrewRef;
	auth?: {
		secretRef?: string;
	};
}

export interface MCPCatalogStatus {
	phase?: string;
	message?: string;
	conditions?: Condition[];
	serversDiscovered?: number;
	serversAllowed?: number;
	serversBlocked?: number;
	lastSync?: string;
	nextSync?: string;
	discoveredServers?: DiscoveredServer[];
}

export interface DiscoveredServer {
	name: string;
	description?: string;
	author?: string;
	version?: string;
	transport?: string;
	categories?: string[];
	githubUrl?: string;
	packageIdentifier?: string;
	registryType?: string;
	qualityDecision?: string;
	qualityReason?: string;
}

// KubemootConfig types
export interface KubemootConfig {
	apiVersion: string;
	kind: 'KubemootConfig';
	metadata: K8sMetadata;
	spec: KubemootConfigSpec;
	status?: KubemootConfigStatus;
}

export interface KubemootConfigSpec {
	defaultImages?: {
		agent?: string;
		mcpGateway?: string;
		ragIndexer?: string;
	};
	defaults?: {
		modelServer?: string;
		embeddingModel?: string;
	};
	// The installation's vector store; its login is never shown.
	vectorStore?: {
		endpoint?: string;
	};
}

export interface KubemootConfigStatus {
	ready?: boolean;
	message?: string;
	/** The Kubemoot release (operator chart version); absent until an operator that reports it reconciles. */
	release?: string;
	conditions?: Condition[];
}

// MCPServerReport types (cluster-scoped)
export interface MCPServerReport {
	apiVersion: string;
	kind: 'MCPServerReport';
	metadata: K8sMetadata;
	spec: MCPServerReportSpec;
	status?: MCPServerReportStatus;
}

export interface MCPServerReportSpec {
	serverName?: string;
	githubUrl?: string;
	registryType?: string;
	packageIdentifier?: string;
	adminVerdict?: 'use' | 'caution' | 'avoid' | '';
	adminNotes?: string;
	adminAuthor?: string;
}

export interface MCPServerReportStatus {
	verdict?: 'use' | 'caution' | 'avoid' | 'untested';
	recommendedTransport?: string;
	recommendedVersion?: string;
	successCount?: number;
	failureCount?: number;
	successRate?: string;
	lastTested?: string;
	lastSuccessful?: string;
	trials?: TrialRecord[];
	chroniclerNotes?: string;
	conditions?: Condition[];
}

export interface TrialRecord {
	version: string;
	transport: string;
	image: string;
	testedAt: string;
	phase: 'deploy' | 'connect' | 'initialize' | 'discover' | 'call';
	success: boolean;
	errorMessage: string;
	toolsFound: number;
	setupRecipe?: string;
}

// Common K8s types
export interface K8sMetadata {
	name: string;
	namespace?: string;
	uid?: string;
	resourceVersion?: string;
	creationTimestamp?: string;
	/** Set while the resource is being deleted and its finalizers run. */
	deletionTimestamp?: string;
	labels?: Record<string, string>;
	annotations?: Record<string, string>;
}

export interface EnvVar {
	name: string;
	value?: string;
	valueFrom?: {
		secretKeyRef?: { name: string; key: string; optional?: boolean };
		configMapKeyRef?: { name: string; key: string; optional?: boolean };
		fieldRef?: { fieldPath: string; apiVersion?: string };
	};
}

export interface ResourceRequirements {
	requests?: Record<string, string>;
	limits?: Record<string, string>;
}

export interface LabelSelectorRequirement {
	key: string;
	operator: 'In' | 'NotIn' | 'Exists' | 'DoesNotExist';
	values?: string[];
}

// Topology types
export interface TopologyNode {
	id: string;
	namespace: string;
	role: 'coordinator' | 'specialist' | 'peer';
	status: 'ready' | 'error' | 'pending';
	endpoint: string;
	toolCount: number;
	peerCount: number;
	description: string;
	labels: Record<string, string>;
}

export interface TopologyEdge {
	id: string;
	// Edges connect agents of one namespace; source and target are agent names in it.
	namespace: string;
	source: string;
	target: string;
}

export interface TopologyResponse {
	nodes: TopologyNode[];
	edges: TopologyEdge[];
}

// Bus contract types: a discussion message with its metadata, and an agent's heartbeat
// from the kubemoot_agent_state bucket. Generated from operator/pkg/bus/schema.
export type { AgentHeartbeat, DiscussionMessage, DiscussionMetadata } from './bus';

// Crew types
export interface Crew {
	apiVersion: string;
	kind: 'Crew';
	metadata: K8sMetadata;
	spec: CrewSpec;
	status?: CrewStatus;
}

export interface CrewSpec {
	description?: string;
	/** The CrewArchetype the crew runs on; none runs on the install default. */
	archetype?: { name: string };
	/** The CrewSchedulingPolicy of the crew's namespace that places its model calls; none uses the archetype's default. */
	schedulingPolicyRef?: string;
	discussion?: {
		enabled?: boolean;
		resources?: Record<string, string>;
	};
}

export interface CrewStatus {
	phase?: string;
	ready?: boolean;
	discussionEndpoint?: string;
	coordinatorRef?: string;
	agentCount?: number;
	message?: string;
	conditions?: Condition[];
	/** The CrewArchetype the crew runs on, resolved by the operator. */
	archetype?: string;
	/** The crew's last retention cleanup. */
	retention?: CrewRetentionStatus;
	/** The crew's agents with what the operator observed of each; an agent that reported nothing has no context. */
	agents?: CrewAgentStatus[];
	/** The summed context sizes of the agents that reported; absent while none has. */
	context?: CrewContextStatus;
}

/** One agent of the crew in the Crew status. */
export interface CrewAgentStatus {
	name: string;
	context?: AgentContextStatus;
}

/** What an agent's context costs, as the agent measured it. Tokens are the model server's own count. */
export interface AgentContextStatus {
	promptChars: number;
	toolChars: number;
	tools: number;
	models?: ModelContextStatus[];
}

/** The prompt tokens one model's server counted for an agent. */
export interface ModelContextStatus {
	name: string;
	lastPromptTokens: number;
	avgPromptTokens: number;
	samples: number;
}

/** The crew's context size: sums over the agents that reported. */
export interface CrewContextStatus {
	promptChars: number;
	toolChars: number;
	reportingAgents: number;
}

export interface CrewRetentionStatus {
	lastRunTime?: string;
	removed?: { conversations?: number; memory?: number; other?: number };
	error?: string;
}

// Moot types: the parts of a Moot the dashboard reads. A namespace holds at most one, named moot.
export interface Moot {
	apiVersion: string;
	kind: 'Moot';
	metadata: K8sMetadata;
	spec?: MootSpec;
	status?: MootStatus;
}

export interface MootSpec {
	/** The MootArchetype the Moot runs on; none runs on the install default. */
	archetype?: { name: string };
	/** The CrewArchetypes a crew of this Moot may run on; empty allows any. */
	allowedCrewArchetypes?: string[];
	[key: string]: unknown;
}

export interface MootStatus {
	/** The namespace the Moot owns, the result of its namespacePattern; empty until the operator has taken it. */
	namespace?: string;
	/** Whether the Moot created the namespace or adopted it. */
	namespaceOrigin?: 'created' | 'adopted';
	/** The in-cluster address of the namespace's door. */
	doorAddress?: string;
	crews?: { name: string; lifetime?: string }[];
	/** The MootArchetype the Moot runs on, resolved by the operator. */
	archetype?: string;
	conditions?: Condition[];
}

// PromptModule types
export interface PromptModule {
	apiVersion: string;
	kind: 'PromptModule';
	metadata: K8sMetadata;
	spec: PromptModuleSpec;
	status?: PromptModuleStatus;
}

export interface PromptModuleSpec {
	order?: number;
	content?: string;
	/** The file the module provides (ratify.md); none for a legacy module, which is a system file named for the module. */
	file?: string;
	/** What the file is for: system joins system.txt; turn, tool and schema are written under their own name. */
	use?: PromptUse;
}

/** What a prompt file is for. */
export type PromptUse = 'system' | 'turn' | 'tool' | 'schema';

export interface PromptModuleStatus {
	ready?: boolean;
	referencedBy?: string[];
	conditions?: Condition[];
}

// CrewFitness types
export interface CrewFitness {
	apiVersion: string;
	kind: 'CrewFitness';
	metadata: K8sMetadata;
	spec: CrewFitnessSpec;
	status?: CrewFitnessStatus;
}

export interface CrewFitnessSpec {
	crewRef: string;
	testRef: string;
	configMapRef: string;
	ttl?: string;
	/** Multiplies every time gate of the scenario, a decimal string such as "2.5". */
	timeScale?: string;
}

export interface CrewFitnessAssertionResult {
	raw: string;
	passed: boolean;
	message: string;
}

export interface CrewFitnessStatus {
	phase?: 'Pending' | 'Running' | 'Passed' | 'Failed' | 'Error';
	startedAt?: string;
	completedAt?: string;
	durationMs?: number;
	jobRef?: string;
	assertions?: CrewFitnessAssertionResult[];
	error?: string;
	conditions?: Condition[];
}

// CrewFitnessSuite types - N-iteration sweep of fitness scripts against a
// crew. Operator-side reconciler creates per-iteration CrewFitness CRs
// serially (or up to spec.concurrency in parallel), aggregates results,
// and writes an XLSX artifact to the NATS Object Store. Dashboard reads
// the artifact on download.
export interface CrewFitnessSuite {
	apiVersion: string;
	kind: 'CrewFitnessSuite';
	metadata: K8sMetadata;
	spec: CrewFitnessSuiteSpec;
	status?: CrewFitnessSuiteStatus;
}

export interface SuiteScript {
	testRef: string;
	testContent?: string;
	configMapRef?: string;
}

export interface CrewFitnessSuiteSpec {
	crewRef: string;
	description?: string;
	iterations: number;
	concurrency?: number;
	scripts: SuiteScript[];
	perIterationTimeout?: string;
	/** Multiplies every time gate of every scenario, a decimal string such as "2.5". */
	timeScale?: string;
	artifactRetention?: string;
	purgeMemory?: boolean;
	/** PerTrial (default) clears crew memory before every trial; PerSuite once. */
	trialIsolation?: 'PerTrial' | 'PerSuite';
	/** Capability suites leave room to improve; Regression suites sit near 100%. */
	purpose?: 'Capability' | 'Regression';
	/** true pauses between iterations; false resumes. */
	suspend?: boolean;
	/** true stops the suite (terminal Cancelled phase). */
	cancel?: boolean;
}

/** One scenario's rollup in status.scenarios (consistency fields only). */
export interface SuiteScenarioResult {
	name: string;
	/** The scenario's time gates with the run's time scale applied. */
	limits?: { maxDuration: string; referenceMaxDuration: string; withinSeconds?: number[] };
	iterations?: number;
	passed?: number;
	/** Share of finished trials that passed, 0-100. */
	passRate?: number;
	/** Every finished trial passed (observed). */
	allPassed?: boolean;
	/** Estimated chance all k trials pass, 0-100 (pass rate raised to k). */
	passAllK?: number;
	/** At least three trials finished and none passed: check the scenario. */
	checkScenario?: boolean;
	/** Why a trial failed its gates (first failed assertion or trial error), at most 160 characters. */
	failureReason?: string;
}

export interface SuiteConsistency {
	meanPassAllK?: number;
	scenariosToCheck?: number;
	/** Set only on a Regression suite: scenarios below a 100% pass rate. */
	regressions?: number;
}

/** Short hashes of the parts of a run's realm that decide comparability. */
export interface RealmDigests {
	servers: string;
	models: string;
	versions: string;
	resources: string;
	isolation: string;
	/** Absent on a run recorded before the time scale existed, which ran at 1. */
	timeScale?: string;
}

export interface RealmSnapshot {
	observedAt: string;
	operatorVersion?: string;
	crewVersion?: string;
	/** The factor the run's time gates were multiplied by, such as "2.5". Absent means 1. */
	timeScale?: string;
	resourceNotes?: string[];
	concurrentSuites?: string[];
	concurrentRuns?: number;
}

/** What a suite run ran on (status.realm); the full record is in the XLSX Realm tab. */
export interface FitnessRealm {
	start?: RealmSnapshot;
	end?: RealmSnapshot;
	digests?: RealmDigests;
	drift?: string[];
	copiedFrom?: { suite: string; runId: string };
}

export interface SuiteArtifactRef {
	bucket: string;
	objectKey: string;
	sizeBytes?: number;
}

/** Progress and mean of the deferred judge pass (status.judge). */
export interface SuiteJudgeStatus {
	phase?: string;
	judged?: number;
	total?: number;
	/** Mean scenario score, 0 to 100, over the scenarios judged so far. */
	mean?: number;
}

export interface CrewFitnessSuiteStatus {
	phase?: 'Pending' | 'Running' | 'Paused' | 'Completed' | 'Failed' | 'Error' | 'Cancelled' | 'ToolSmokeFailed';
	runId?: string;
	/** The run's resolved time scale. */
	timeScale?: string;
	startedAt?: string;
	completedAt?: string;
	iterationsTotal?: number;
	iterationsCompleted?: number;
	passed?: number;
	failed?: number;
	errored?: number;
	artifactRef?: SuiteArtifactRef;
	error?: string;
	scenarios?: SuiteScenarioResult[];
	consistency?: SuiteConsistency;
	realm?: FitnessRealm;
	judge?: SuiteJudgeStatus;
	conditions?: Condition[];
}

// List types
export interface KubemootList<T> {
	apiVersion: string;
	kind: string;
	metadata: { resourceVersion?: string };
	items: T[];
}

// Archetypes, Recruitments and the other declared kinds that have a read-only page.

export interface ArchetypeSignal {
	name: string;
	meaning?: string;
	terminal?: boolean;
	addressed?: boolean;
	startsRecheck?: boolean;
}

export interface CrewArchetypeSpec {
	description?: string;
	/** The default scheduling policy of the crews on this archetype that name none. */
	scheduling?: { rules?: { phase: string }[]; qualityBias?: Record<string, string>; placementPolicy?: string };
	roles?: { name: string; description?: string }[];
	phases?: { name: string; role?: string; description?: string }[];
	signals?: ArchetypeSignal[];
	recheck?: { maxRounds?: number };
	review?: { convene?: string; fallback?: string; generalists?: string; order?: string; when?: string };
	ratify?: { enabled?: boolean; maxRounds?: number; roster?: string };
	stateMachine?: { initial: string; transitions: { from: string; to: string; on?: string }[] };
}

export interface CrewArchetype {
	apiVersion: string;
	kind: 'CrewArchetype';
	metadata: K8sMetadata;
	spec: CrewArchetypeSpec;
	status?: {
		valid?: boolean;
		message?: string;
		/** The behavior files by role; the entry with no role holds the files every role takes. */
		files?: { role?: string; files?: string[] }[];
		conditions?: Condition[];
	};
}

export interface MootArchetype {
	apiVersion: string;
	kind: 'MootArchetype';
	metadata: K8sMetadata;
	spec: { description?: string; recruit?: { scope?: string; maxPerDiscussion?: number } };
	status?: { valid?: boolean; message?: string; files?: string[]; conditions?: Condition[] };
}

export interface Recruitment {
	apiVersion: string;
	kind: 'Recruitment';
	metadata: K8sMetadata;
	spec: {
		requestId?: string;
		threadId?: string;
		conversationId?: string;
		crew?: string;
		scope?: string;
		templates?: string[];
		definition?: string;
		purpose?: string;
		moot?: string;
		[key: string]: unknown;
	};
	status?: {
		phase?: string;
		reason?: string;
		message?: string;
		agents?: string[];
		crew?: string;
		/** True once the conversation that asked has ended, so the recruited help is retired. */
		conversationEnded?: boolean;
		approval?: Record<string, unknown>;
		decision?: Record<string, unknown>;
	};
}

/** A kind whose page reads its spec and status generically: no field is typed beyond the common ones. */
export interface DeclaredObject {
	apiVersion: string;
	kind: string;
	metadata: K8sMetadata;
	spec?: Record<string, unknown>;
	status?: Record<string, unknown> & { conditions?: Condition[]; message?: string; ready?: boolean; phase?: string };
}
