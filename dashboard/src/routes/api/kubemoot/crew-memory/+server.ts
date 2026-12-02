import type { RequestHandler } from './$types';
import { doorPath } from '#lib/server/crew-door.js';
import { gateRequest, proxyGateway, refusal } from '#lib/server/gateway.js';
import { factsOf } from '#lib/server/crew-memory-facts.js';
import { isNamespace, isToken } from '#lib/crewScope.js';

/**
 * Reads a crew's working-memory facts through the crew's door, as the signed-in person: the
 * gateway checks their token and right to the crew and answers from the crew's memory store. The
 * dashboard holds no NATS credential that could read the store.
 *
 *   GET /api/kubemoot/crew-memory?crew=homelab-pilot&namespace=ns  -> { namespace, crew, facts }
 *
 * A crew's door is one per namespace and crew, so both are required. The gateway answers
 * { facts: [...] } (a bare list is read alike); each fact keeps the fields the page shows.
 */
export const GET: RequestHandler = async ({ url }) => {
	const crew = url.searchParams.get('crew');
	const namespace = url.searchParams.get('namespace');
	if (!crew) return refusal(400, 'crew is required');
	if (!namespace) return refusal(400, "namespace is required: a crew's memory is read through that crew's door");
	if (!isNamespace(namespace) || !isToken(crew)) return refusal(400, 'invalid namespace or crew');
	const stopped = await gateRequest(namespace, crew);
	if (stopped) return stopped;
	return proxyGateway(namespace, crew, doorPath.memory(crew), {}, async (upstream) => {
		const body = await upstream.json().catch(() => null);
		return Response.json({ namespace, crew, facts: factsOf(namespace, crew, body) }, { headers: { 'Cache-Control': 'no-store' } });
	});
};
