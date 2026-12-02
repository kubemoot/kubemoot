import type { RequestHandler } from './$types';
import { doorOnly } from '#lib/server/crew-door.js';

/**
 * GET /api/nats/crews
 *
 * A crew's share of the stores is not read here: the dashboard's NATS credential is the observer
 * of the cluster account, which cannot list a stream's subjects or an object store.
 */
export const GET: RequestHandler = () => doorOnly("A crew's storage use");
