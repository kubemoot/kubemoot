// The layers the agents of a namespace receive, read from each agent's `<agent>-policy` ConfigMap with the
// person's own token. One read for the page, in place of one request for each agent.

import { readAgentPrompt } from '#lib/server/agent-prompt.js';
import { agentsOfCrew, type ReceivedLayers } from '#lib/prompt-received.js';

interface AgentRef {
	metadata: { name: string; labels?: Record<string, string> };
}

/** The (module, layer) pairs the agents in view receive, and how many agents' ConfigMaps could not be read. */
export async function readReceived(namespace: string, agents: readonly AgentRef[], crew: string): Promise<ReceivedLayers> {
	const inView = agentsOfCrew(agents, crew);
	const reads = await Promise.allSettled(inView.map((a) => readAgentPrompt(namespace, a.metadata.name, true)));
	const pairs = new Map<string, { module: string; layer: string }>();
	let unreadable = 0;
	for (const read of reads) {
		const layers = read.status === 'fulfilled' ? read.value.layers : null;
		if (!layers) {
			unreadable++;
			continue;
		}
		for (const s of layers.sources) pairs.set(`${s.layer}/${s.module}`, { module: s.module, layer: s.layer });
	}
	return { agents: inView.length, unreadable, received: [...pairs.values()] };
}
