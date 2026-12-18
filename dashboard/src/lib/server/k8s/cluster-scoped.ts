/** The kinds that have no namespace: one object serves every namespace, so a read names no namespace. */
export const CLUSTER_SCOPED: ReadonlySet<string> = new Set(['kubemootconfigs', 'busaccesses', 'crewarchetypes', 'mootarchetypes']);
