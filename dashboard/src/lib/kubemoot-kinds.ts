/**
 * The Kubemoot kinds the dashboard reads, in one table for the server and the browser. A kind with
 * \`cluster\` has no namespace: one object serves every namespace. A kind with \`menu\` has a list page
 * that shows the namespace menu in place of the Moot selector.
 */
export interface KubemootKind {
	plural: string;
	kind: string;
	cluster?: true;
	menu?: true;
}

export const KUBEMOOT_KINDS = {
	modelservers: { plural: 'modelservers', kind: 'ModelServer', menu: true },
	models: { plural: 'models', kind: 'Model', menu: true },
	embeddingmodels: { plural: 'embeddingmodels', kind: 'EmbeddingModel', menu: true },
	mcpservers: { plural: 'mcpservers', kind: 'MCPServer', menu: true },
	mcpgateways: { plural: 'mcpgateways', kind: 'MCPGateway', menu: true },
	mcpqualitypolicies: { plural: 'mcpqualitypolicies', kind: 'MCPQualityPolicy', menu: true },
	mcpcatalogs: { plural: 'mcpcatalogs', kind: 'MCPCatalog', menu: true },
	ragsources: { plural: 'ragsources', kind: 'RAGSource', menu: true },
	agents: { plural: 'agents', kind: 'Agent' },
	mcpserverreports: { plural: 'mcpserverreports', kind: 'MCPServerReport' },
	kubemootconfigs: { plural: 'kubemootconfigs', kind: 'KubemootConfig', cluster: true },
	crews: { plural: 'crews', kind: 'Crew' },
	crewfitnesses: { plural: 'crewfitnesses', kind: 'CrewFitness', menu: true },
	crewfitnesssuites: { plural: 'crewfitnesssuites', kind: 'CrewFitnessSuite', menu: true },
	promptmodules: { plural: 'promptmodules', kind: 'PromptModule', menu: true },
	busaccesses: { plural: 'busaccesses', kind: 'BusAccess', cluster: true },
	crewarchetypes: { plural: 'crewarchetypes', kind: 'CrewArchetype', cluster: true },
	crewschedulingpolicies: { plural: 'crewschedulingpolicies', kind: 'CrewSchedulingPolicy', menu: true },
	mootarchetypes: { plural: 'mootarchetypes', kind: 'MootArchetype', cluster: true },
	notificationsinks: { plural: 'notificationsinks', kind: 'NotificationSink', menu: true },
	recruitments: { plural: 'recruitments', kind: 'Recruitment', menu: true },
	rerankmodels: { plural: 'rerankmodels', kind: 'RerankModel', menu: true },
	skills: { plural: 'skills', kind: 'Skill', menu: true }
} as const satisfies Record<string, KubemootKind>;

/** The kinds that have no namespace. */
export const CLUSTER_SCOPED_PLURALS: readonly string[] = Object.values(KUBEMOOT_KINDS as Record<string, KubemootKind>)
	.filter((k) => k.cluster)
	.map((k) => k.plural);

/** The kinds whose list page shows the namespace menu. */
export const NAMESPACE_MENU_PLURALS: readonly string[] = Object.values(KUBEMOOT_KINDS as Record<string, KubemootKind>)
	.filter((k) => k.menu)
	.map((k) => k.plural);
