import type { RequestHandler } from './$types';
import { readAgentPrompt } from '#lib/server/agent-prompt.js';
import { isToken } from '#lib/crewScope.js';
import { guardNamespace } from '#lib/server/scope.js';

/**
 * Returns the agent's prompt from its `<agent>-policy` ConfigMap: the assembled `system.txt`, every other
 * key (the turn, tool and schema files, and application.properties for the agent-runtime SmallRye config),
 * `layers.json` parsed (which layer and module each file came from), and the PromptModules of the layers
 * so the page can say which file replaced which. With `?fields=layers` only the parsed layers come back,
 * which is what a PromptModule page needs to count the agents that use it.
 */
export const GET: RequestHandler = async ({ params, url }) => {
	const namespace = url.searchParams.get('namespace') || 'kubemoot';
	const denied = await guardNamespace(namespace);
	if (denied) return denied;
	const { name } = params;
	if (!isToken(name)) {
		return Response.json({ error: 'name is required' }, { status: 400 });
	}

	const policyName = `${name}-policy`;
	try {
		const layersOnly = url.searchParams.get('fields') === 'layers';
		return Response.json(layersOnly ? await readAgentPrompt(namespace, name, true) : await readAgentPrompt(namespace, name, false));
	} catch (e) {
		const message = e instanceof Error ? e.message : 'Failed to read agent policy ConfigMap';
		return Response.json({ error: message, configMapName: policyName, namespace }, { status: 404 });
	}
};
