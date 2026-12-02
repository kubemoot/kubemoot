import type { RequestHandler } from './$types';
import { kubeFailure } from '#lib/server/k8s/errors.js';
import { getMoot } from '#lib/server/k8s/index.js';
import { guardNamespace } from '#lib/server/scope.js';

// One Moot, read with the signed-in person's own token: their RBAC decides whether they see it.
export const GET: RequestHandler = async ({ params, url }) => {
	const namespace = url.searchParams.get('namespace') || '';
	const denied = await guardNamespace(namespace);
	if (denied) return denied;
	try {
		return Response.json(await getMoot(namespace, params.name));
	} catch (e) {
		return kubeFailure(e, 'Failed to get Moot');
	}
};
