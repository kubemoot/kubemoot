import type { RequestHandler } from './$types';
import { getHandler } from '#lib/server/kind-routes.js';

export const GET: RequestHandler = getHandler('crewschedulingpolicies');
