import type { RequestHandler } from './$types';
import { listHandler } from '#lib/server/kind-routes.js';

export const GET: RequestHandler = listHandler('crewschedulingpolicies');
