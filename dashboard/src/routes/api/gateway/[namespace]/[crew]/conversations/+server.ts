import type { RequestHandler } from './$types';
import { accessReasonHeaders, gateRequest, proxyGateway, refusal } from '#lib/server/gateway.js';

/**
 * GET /api/gateway/{namespace}/{crew}/conversations
 *
 * The conversations the signed-in person started with this crew, listed by the crew's door with
 * their own token, each with its first question: the door shows a person only their own.
 *
 * With `all=true` the door lists every caller's conversations, each with its owner's id. The door
 * allows that only to a person who holds `list` on `crews/conversations` there, and only with a
 * reason (the Kubemoot-Access-Reason header, 1 to 200 characters), which it records in its audit
 * log. This route sends no such request without a reason, and decides nothing about the right.
 */
export const GET: RequestHandler = async ({ params, url, request }) => {
	const all = url.searchParams.get('all') === 'true';
	const reason = accessReasonHeaders(request);
	if (!reason.ok) return refusal(400, reason.error);
	if (all && Object.keys(reason.headers).length === 0) {
		return refusal(400, "Listing every caller's conversations needs a reason of 1 to 200 characters.");
	}
	const stopped = await gateRequest(params.namespace, params.crew);
	if (stopped) return stopped;
	const limit = url.searchParams.get('limit');
	const query = new URLSearchParams();
	if (limit && /^\d{1,3}$/.test(limit)) query.set('limit', limit);
	if (all) query.set('all', 'true');
	const suffix = query.size > 0 ? `?${query}` : '';
	return proxyGateway(
		params.namespace,
		params.crew,
		`/api/v1/discussions/${params.crew}${suffix}`,
		{ headers: all ? reason.headers : {} },
		async (upstream) => Response.json(await upstream.json(), { headers: { 'Cache-Control': 'no-store' } })
	);
};
