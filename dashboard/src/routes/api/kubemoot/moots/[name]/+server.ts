import type { RequestHandler } from './$types';
import { jsonError } from '#lib/server/json-error.js';
import { kubeFailure, kubeStatus } from '#lib/server/k8s/errors.js';
import { getMoot } from '#lib/server/k8s/index.js';
import { guardNamespace } from '#lib/server/scope.js';

// One Moot among those the signed-in person may see. The operator's Moot list, read as the person, holds only
// the Moots whose namespace they may get crews in, so a Moot they may not see answers 404, as if it were not there.
export const GET: RequestHandler = async ({ params }) => {
	try {
		const moot = await getMoot(params.name);
		const denied = await guardNamespace(moot.status?.namespace ?? '');
		return denied ?? Response.json(moot);
	} catch (e) {
		if (kubeStatus(e) === 404) return jsonError(404, e instanceof Error ? e.message : 'Moot not found');
		return kubeFailure(e, 'Failed to get Moot');
	}
};
