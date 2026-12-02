import type { RequestHandler } from './$types';
import { kubeFailure } from '#lib/server/k8s/errors.js';
import { readableMoots } from '#lib/server/k8s/readable.js';

// The Moot of each namespace the signed-in person may read, for the Moot page: the door address,
// the crews and the conditions. Each Moot is read with the person's own token; one they may not
// read is a row that says so, never a missing one.
export const GET: RequestHandler = async () => {
	try {
		return Response.json({ moots: await readableMoots() }, { headers: { 'Cache-Control': 'no-store' } });
	} catch (e) {
		return kubeFailure(e, 'Failed to list Moots');
	}
};
