import type { RequestHandler } from './$types';
import { kubeFailure } from '#lib/server/k8s/errors.js';
import { readableDirectory } from '#lib/server/k8s/readable.js';

// The crews the signed-in person may read and the Moot each sits in, for the top-bar selectors.
// Each namespace is read with the person's own token and listed on its own, so a person with
// rights in one namespace sees that one and no other; nothing is listed cluster-wide for them.
export const GET: RequestHandler = async () => {
	try {
		return Response.json(await readableDirectory(), { headers: { 'Cache-Control': 'no-store' } });
	} catch (e) {
		return kubeFailure(e, 'Failed to list crews');
	}
};
