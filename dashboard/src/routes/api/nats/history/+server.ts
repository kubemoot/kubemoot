import type { RequestHandler } from './$types';
import { doorOnly } from '#lib/server/crew-door.js';

/**
 * GET /api/nats/history
 *
 * Stored discussion history is not served here: the dashboard's NATS credential is the observer
 * of the cluster account, which holds no JetStream grant. A person's conversations are listed and
 * read through the crew's door as the person asking: /api/gateway/{namespace}/{crew}/conversations
 * and /api/gateway/{namespace}/{crew}/{conversationId}/stream.
 */
export const GET: RequestHandler = () => doorOnly('Stored discussion history');
