// Reads an agent's prompt: its `<agent>-policy` ConfigMap (system.txt, one key for each turn, tool and schema
// file, layers.json) and the PromptModules the layers came from, so the page can say which file replaced
// which. The modules are read with the person's own rights; when they cannot be listed the files still show,
// from the ConfigMap, and the reading says what was missing.

import { deniedMessage, isDenied } from '#lib/server/k8s/errors.js';
import { listPromptModules, readConfigMap } from '#lib/server/k8s/index.js';
import { infraNamespace } from '#lib/server/mode.js';
import { namespaceAllowed } from '#lib/server/scope.js';
import { LAYERS_KEY, parseLayers, SYSTEM_KEY, trimCandidates, type ParsedLayers, type PromptData } from '#lib/prompt-layers.js';
import type { PromptModule } from '#lib/types/kubemoot.js';

/** The layers of an agent, and nothing else: what a PromptModule page needs to count the agents that use it. */
export interface LayersOnly {
	configMapName: string;
	namespace: string;
	layers: ParsedLayers | null;
}

function layersOf(data: Record<string, string>): ParsedLayers | null {
	return LAYERS_KEY in data ? parseLayers(data[LAYERS_KEY]) : null;
}

/** The namespaces whose modules make up the prompt: the agent's, and the operator's where the base and archetype files live. */
async function moduleNamespaces(namespace: string): Promise<string[]> {
	const operator = infraNamespace();
	if (operator === namespace || !(await namespaceAllowed(operator, 'infra'))) return [namespace];
	return [namespace, operator];
}

async function listModules(namespace: string): Promise<{ modules: PromptModule[]; problem: string | null }> {
	const namespaces = await moduleNamespaces(namespace);
	const lists = await Promise.allSettled(namespaces.map((ns) => listPromptModules(ns)));
	const modules = lists.flatMap((l) => (l.status === 'fulfilled' ? l.value.items : []));
	const failed = lists.find((l): l is PromiseRejectedResult => l.status === 'rejected');
	if (!failed) return { modules, problem: null };
	const why = isDenied(failed.reason) ? deniedMessage(failed.reason) : 'The prompt modules could not be listed.';
	return { modules, problem: `Which file replaced which may be incomplete: ${why}` };
}

/** The ConfigMap of the agent, as the page needs it, or only its layers. Throws what the Kubernetes read threw. */
export async function readAgentPrompt(namespace: string, agent: string, layersOnly: false): Promise<PromptData>;
export async function readAgentPrompt(namespace: string, agent: string, layersOnly: true): Promise<LayersOnly>;
export async function readAgentPrompt(namespace: string, agent: string, layersOnly: boolean): Promise<PromptData | LayersOnly> {
	const configMapName = `${agent}-policy`;
	const cm = await readConfigMap(namespace, configMapName);
	const data = cm.data ?? {};
	const layers = layersOf(data);
	if (layersOnly) return { configMapName, namespace, layers };
	const { modules, problem } = await listModules(namespace);
	return {
		configMapName,
		namespace,
		operatorNamespace: infraNamespace(),
		systemPrompt: data[SYSTEM_KEY] ?? null,
		keys: Object.keys(data),
		data,
		layers,
		modules: trimCandidates(modules, layers?.sources ?? []),
		modulesProblem: problem
	};
}
