import type { RequestHandler } from './$types';
import { doorOnly } from '#lib/server/crew-door.js';

/**
 * GET /api/nats/stream
 *
 * The dashboard's NATS credential is the observer of the cluster account: it reads the live feed
 * (/api/nats/subscribe) and cannot open a JetStream consumer, so a replay of the discussion
 * stream is not served here. A conversation's replay comes through the crew's door:
 * /api/gateway/{namespace}/{crew}/{conversationId}/stream.
 */
export const GET: RequestHandler = () => doorOnly('Replaying the discussion stream');
