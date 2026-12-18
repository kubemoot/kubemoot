/**
 * The Kubemoot kinds the dashboard reads, in one table for the server and the browser. A kind with
 * \`cluster\` has no namespace: one object serves every namespace.
 */
export interface KubemootKind {
	plural: string;
	kind: string;
	cluster?: true;
}

export const KUBEMOOT_KINDS = {
	modelservers: { plural: 'modelservers', kind: 'ModelServer' },
	models: { plural: 'models', kind: 'Model' },
	embeddingmodels: { plural: 'embeddingmodels', kind: 'EmbeddingModel' },
	mcpservers: { plural: 'mcpservers', kind: 'MCPServer' },
	mcpgateways: { plural: 'mcpgateways', kind: 'MCPGateway' },
	mcpqualitypolicies: { plural: 'mcpqualitypolicies', kind: 'MCPQualityPolicy' },
	mcpcatalogs: { plural: 'mcpcatalogs', kind: 'MCPCatalog' },
	ragsources: { plural: 'ragsources', kind: 'RAGSource' },
	agents: { plural: 'agents', kind: 'Agent' },
	mcpserverreports: { plural: 'mcpserverreports', kind: 'MCPServerReport' },
	kubemootconfigs: { plural: 'kubemootconfigs', kind: 'KubemootConfig', cluster: true },
	crews: { plural: 'crews', kind: 'Crew' },
	crewfitnesses: { plural: 'crewfitnesses', kind: 'CrewFitness' },
	crewfitnesssuites: { plural: 'crewfitnesssuites', kind: 'CrewFitnessSuite' },
	promptmodules: { plural: 'promptmodules', kind: 'PromptModule' },
	busaccesses: { plural: 'busaccesses', kind: 'BusAccess', cluster: true },
	crewarchetypes: { plural: 'crewarchetypes', kind: 'CrewArchetype', cluster: true },
	crewschedulingpolicies: { plural: 'crewschedulingpolicies', kind: 'CrewSchedulingPolicy' },
	mootarchetypes: { plural: 'mootarchetypes', kind: 'MootArchetype', cluster: true },
	notificationsinks: { plural: 'notificationsinks', kind: 'NotificationSink' },
	recruitments: { plural: 'recruitments', kind: 'Recruitment' },
	rerankmodels: { plural: 'rerankmodels', kind: 'RerankModel' },
	skills: { plural: 'skills', kind: 'Skill' }
} as const satisfies Record<string, KubemootKind>;

/** The kinds that have no namespace. */
export const CLUSTER_SCOPED_PLURALS: readonly string[] = Object.values(KUBEMOOT_KINDS as Record<string, KubemootKind>)
	.filter((k) => k.cluster)
	.map((k) => k.plural);
