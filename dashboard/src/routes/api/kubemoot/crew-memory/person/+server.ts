import type { RequestHandler } from './$types';
import { doorPath } from '#lib/server/crew-door.js';
import { gateRequest, proxyGateway, refusal } from '#lib/server/gateway.js';
import { isNamespace, isToken } from '#lib/crewScope.js';

/**
 * A person's own memory, downloaded through the door as the signed-in person: the gateway has
 * authenticated them, and only the gateway may export a person's scope. It answers with the
 * person's facts and no one else's.
 *
 *   GET /api/kubemoot/crew-memory/person?namespace=&crew=  -> a JSON file { facts: [...] }
 *
 * The crew names the door the request goes through (a Moot's crews share one); the facts are the
 * person's in the whole Moot. Read-only.
 */
export const GET: RequestHandler = async ({ url }) => {
	const namespace = url.searchParams.get('namespace');
	const crew = url.searchParams.get('crew');
	if (!namespace || !crew || !isNamespace(namespace) || !isToken(crew)) return refusal(400, 'a valid namespace and crew are required');
	const stopped = await gateRequest(namespace, crew);
	if (stopped) return stopped;
	return proxyGateway(namespace, crew, doorPath.personMemory, {}, async (upstream) => {
		const body = await upstream.text();
		return new Response(body, {
			headers: {
				'Content-Type': 'application/json',
				'Content-Disposition': 'attachment; filename="my-memory.json"',
				'Cache-Control': 'no-store'
			}
		});
	});
};
