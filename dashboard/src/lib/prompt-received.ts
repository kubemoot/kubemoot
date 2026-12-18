// Which shared prompt modules (the ones that live in the operator's namespace) the agents in view receive.
// The source of truth is each agent's merged layer map, layers.json of its `<agent>-policy` ConfigMap. When a
// person may not read that ConfigMap, the base and archetype layers stand in for it: every agent receives them.

import { CREW_LABEL } from '#lib/crew-narrowing.js';
import { candidateOf, type Layer, type LayerSource } from '#lib/prompt-layers.js';
import type { PromptModule } from '#lib/types/kubemoot.js';

/** The layers every agent receives, whatever its own settings: the files of the operator's shared modules. */
export const GENERAL_LAYERS: readonly Layer[] = ['base', 'moot-archetype', 'crew-archetype'];

/** What was read of one agent's layers: its entries, or null when its ConfigMap could not be read. */
export type AgentLayers = readonly LayerSource[] | null;

interface LabelledAgent {
	metadata: { labels?: Record<string, string> };
}

/** The agents of a chosen crew; every agent when no crew is chosen ('' is All). */
export function agentsOfCrew<T extends LabelledAgent>(agents: readonly T[], crew: string): T[] {
	return crew === '' ? [...agents] : agents.filter((a) => a.metadata.labels?.[CREW_LABEL] === crew);
}

function receivedBy(module: PromptModule, layers: AgentLayers): boolean {
	const layer = candidateOf(module).layer;
	if (layers === null) return GENERAL_LAYERS.includes(layer);
	return layers.some((s) => s.module === module.metadata.name && s.layer === layer);
}

/** The shared modules at least one of the agents receives; a module no agent receives is left out. */
export function receivedShared(shared: readonly PromptModule[], agents: readonly AgentLayers[]): PromptModule[] {
	return shared.filter((m) => agents.some((layers) => receivedBy(m, layers)));
}

/** What the server read for the agents in view: the (module, layer) pairs they receive, and how many ConfigMaps it could not read. */
export interface ReceivedLayers {
	agents: number;
	unreadable: number;
	received: { module: string; layer: string }[];
}

/**
 * The shared modules the agents in view receive, from what the server read. For the agents whose ConfigMap
 * could not be read, the base and archetype layers stand in, and `unreadable` says how many there were.
 */
export function receivedFromRead(shared: readonly PromptModule[], read: ReceivedLayers | null): PromptModule[] {
	if (read === null) return [];
	const pairs = new Set(read.received.map((r) => `${r.layer}/${r.module}`));
	return shared.filter((m) => {
		const layer = candidateOf(m).layer;
		return pairs.has(`${layer}/${m.metadata.name}`) || (read.unreadable > 0 && GENERAL_LAYERS.includes(layer));
	});
}

/** The one quiet line for a page that showed layers by their kind because some ConfigMaps could not be read; null when all were read. */
export function unreadableNote(read: ReceivedLayers | null): string | null {
	if (read === null || read.unreadable === 0) return null;
	const noun = read.unreadable === 1 ? "agent's prompt layers" : "agents' prompt layers";
	return `${read.unreadable} ${noun} could not be read; shared modules shown by layer.`;
}
