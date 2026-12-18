import type { RequestHandler } from './$types';
import { kubeFailure } from '#lib/server/k8s/errors.js';
import { listAgents } from '#lib/server/k8s/index.js';
import { guardNamespace } from '#lib/server/scope.js';
import { readReceived } from '#lib/server/prompt-received.js';

/**
 * GET /api/kubemoot/prompt-received?namespace=<ns>&crew=<crew>
 *
 * Which (module, layer) pairs the agents of the Moot's namespace receive, from each agent's layers.json, for
 * the chosen crew or, with no crew, for every crew. `unreadable` counts the agents whose ConfigMap the person
 * may not read; the page then shows the shared base and archetype layers in its place and says so.
 */
export const GET: RequestHandler = async ({ url }) => {
	const namespace = url.searchParams.get('namespace') ?? '';
	if (namespace === '') return Response.json({ error: 'namespace is required' }, { status: 400 });
	const denied = await guardNamespace(namespace);
	if (denied) return denied;
	try {
		const { items } = await listAgents(namespace);
		return Response.json(await readReceived(namespace, items, url.searchParams.get('crew') ?? ''));
	} catch (e) {
		return kubeFailure(e, 'Failed to read the prompt layers of the agents');
	}
};
