import type { RequestHandler } from './$types';
import { kubeFailure } from '#lib/server/k8s/errors.js';
import { listMoots } from '#lib/server/k8s/index.js';
import { scopeItems } from '#lib/server/scope.js';

// The Moots the signed-in person may see, from the operator's Moot list read as the person: only the Moots
// whose namespace they may get crews in. A Moot whose namespace this instance does not serve is left out.
export const GET: RequestHandler = async () => {
	try {
		const items = await scopeItems(await listMoots(), (m) => m.status?.namespace ?? '');
		return Response.json({ items }, { headers: { 'Cache-Control': 'no-store' } });
	} catch (e) {
		return kubeFailure(e, 'Failed to list Moots');
	}
};
