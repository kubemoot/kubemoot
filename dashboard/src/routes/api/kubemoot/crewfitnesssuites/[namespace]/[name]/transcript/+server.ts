import type { RequestHandler } from './$types';
import { readSuiteJson, suiteDoor } from '#lib/server/fitness-door.js';

/**
 * GET /api/kubemoot/crewfitnesssuites/{namespace}/{name}/transcript?key=...
 *
 * Returns a single per-iteration transcript JSON (the fitness-runner's
 * RunOutcome: assertions + the full SSE event timeline + run metadata), read through the door
 * of the crew the suite measures as the signed-in person. The key must fall within this
 * suite's prefix - guards against reading another suite's (or arbitrary) objects via a
 * crafted key.
 */
export const GET: RequestHandler = async ({ params, url }) => {
	const { namespace, name } = params;
	const key = url.searchParams.get('key');
	if (!key) {
		return Response.json({ error: 'key required' }, { status: 400 });
	}
	const prefix = `${namespace}/${name}/`;
	if (!key.startsWith(prefix) || key.includes('..')) {
		return Response.json({ error: 'key outside this suite' }, { status: 400 });
	}
	const suite = await suiteDoor(namespace, name);
	if (suite instanceof Response) return suite;
	const read = await readSuiteJson(suite, key);
	if (read instanceof Response) return read;
	if (!read.value) {
		return Response.json({ error: 'transcript not found (TTL-pruned or never written)' }, { status: 404 });
	}
	return Response.json(read.value);
};
