// Which agents use a PromptModule: by spec.promptRefs, by the layers.json of their prompt, or both.

import type { PromptModule } from '#lib/types/kubemoot.js';
import { candidateOf, type Layer, type LayerSource } from '#lib/prompt-layers.js';

/** The agents (by the key the map uses) whose layers.json names the module in the layer, for a PromptModule's "Referenced by". */
export function layerMembers(moduleName: string, layer: Layer, layers: ReadonlyMap<string, readonly LayerSource[]>): string[] {
	return [...layers]
		.filter(([, sources]) => sources.some((s) => s.module === moduleName && s.layer === layer))
		.map(([agent]) => agent)
		.sort((a, b) => a.localeCompare(b));
}

/** The layer a PromptModule is in: its label, else the crew layer. */
export function layerOfModule(m: PromptModule): Layer {
	return candidateOf(m).layer;
}

/** An agent that uses a module, and how: it lists it in spec.promptRefs, its layers.json names it, or both. */
export interface ModuleUser {
	/** namespace/name */
	key: string;
	name: string;
	namespace: string;
	via: ('promptRefs' | 'layers')[];
}

interface AgentLike {
	metadata: { name: string; namespace?: string };
	spec?: unknown;
}

/** The names an agent lists in spec.promptRefs (the field's two places in the CRD's history). */
export function promptRefsOf(agent: AgentLike): string[] {
	const spec = (agent.spec ?? {}) as { prompt?: { promptRefs?: string[] }; promptRefs?: string[] };
	return spec.prompt?.promptRefs ?? spec.promptRefs ?? [];
}

/**
 * The agents that use a PromptModule: those whose spec.promptRefs lists it, and those whose layers.json
 * (by key namespace/name) names it in its layer. An agent that does both is listed once, with both reasons.
 */
export function moduleUsers(
	moduleName: string,
	layer: Layer,
	agents: readonly AgentLike[],
	layers: ReadonlyMap<string, readonly LayerSource[]>
): ModuleUser[] {
	const inLayers = new Set(layerMembers(moduleName, layer, layers));
	const users: ModuleUser[] = [];
	for (const agent of agents) {
		const namespace = agent.metadata.namespace ?? '';
		const key = `${namespace}/${agent.metadata.name}`;
		const via: ModuleUser['via'] = [];
		if (promptRefsOf(agent).includes(moduleName)) via.push('promptRefs');
		if (inLayers.has(key)) via.push('layers');
		if (via.length > 0) users.push({ key, name: agent.metadata.name, namespace, via });
	}
	return users.sort((a, b) => a.key.localeCompare(b.key));
}
