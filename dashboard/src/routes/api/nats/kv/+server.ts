import type { RequestHandler } from './$types';
import { doorOnly } from '#lib/server/crew-door.js';

/**
 * GET /api/nats/kv
 *
 * Key-value buckets are not read here: the dashboard's NATS credential is the observer of the
 * cluster account, which holds no JetStream grant. Agent heartbeats are not served by a crew's
 * door yet, so the answer says so and the pages show what the Kubernetes API holds.
 */
export const GET: RequestHandler = () => doorOnly('Agent heartbeats');
