import type { RequestHandler } from './$types';
import { accessReasonHeaders, gateRequest, notSignedIn, refusal } from '#lib/server/gateway.js';
import { readTurns } from '#lib/server/conversation-turns.js';
import { MootDoorDenied } from '#lib/server/k8s/moot-door.js';

/**
 * GET /api/gateway/{namespace}/{crew}/{conversationId}/turns
 *
 * The conversation's turns, each with its question and, when it has ended, its answer, read
 * through the crew's door as the signed-in person: the door shows a person only their own
 * conversations (another caller's only to an operator who gives a reason, which is passed on).
 * The client sends a reason only for another caller's conversation; the door decides whether it applies.
 * It is how a conversation older than the open page is read, since the page's own bus credential
 * holds no stored data.
 */
export const GET: RequestHandler = async ({ params, request }) => {
	const reason = accessReasonHeaders(request);
	if (!reason.ok) return refusal(400, reason.error);
	const stopped = await gateRequest(params.namespace, params.crew, params.conversationId);
	if (stopped) return stopped;
	try {
		const read = await readTurns(params.namespace, params.crew, params.conversationId, reason.headers);
		if (!read) return notSignedIn();
		if (!read.ok) return read.response;
		return Response.json({ conversationId: params.conversationId, turns: read.turns }, { headers: { 'Cache-Control': 'no-store' } });
	} catch (err) {
		if (err instanceof MootDoorDenied) return refusal(403, err.message);
		return refusal(502, "The crew's gateway could not be reached.");
	}
};
