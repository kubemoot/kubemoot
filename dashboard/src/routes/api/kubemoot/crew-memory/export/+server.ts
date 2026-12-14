import type { RequestHandler } from './$types';
import { tryCrewScope } from '#lib/crewScope.js';
import { internalFetch } from '#lib/server/internal-tls.js';
import { operatorAuthHeaders, operatorReportBase } from '#lib/server/operator-report.js';
import { guardNamespace } from '#lib/server/scope.js';

/**
 * The memory of a crew, or of the Moot, in the OMPI interchange format, built by the operator (the one
 * implementation of the format) and relayed here, so the viewer's namespace scope
 * applies before the operator is asked.
 *
 *   GET /api/kubemoot/crew-memory/export?namespace=&crew=
 *       -> a zip: the manifest and one memory object per fact of the crew's scope
 *   GET /api/kubemoot/crew-memory/export?namespace=&crew=&scope=moot
 *       -> the same for the Moot's scope, the facts every crew shares; the crew is the one the page is on
 *   GET /api/kubemoot/crew-memory/export?namespace=&crew=&report=true
 *       -> JSON selection report: how many facts and which entries were left out
 *          (by shape or opaque id, never their text)
 *
 * Always screened: a fact that holds a credential is left out. The dashboard acts with its
 * own service account, not the viewer's identity, so it offers no unscreened export (that is
 * kmoot, which runs as the caller), and an allowUnscreened parameter is refused here. A person's
 * own scope is not exported here: the operator cannot read it, a person downloads it through the
 * crew's door (crew-memory/person).
 * The operator is called with the dashboard's service account token, which the operator
 * checks. Read-only: it changes nothing, so a read-only dashboard serves it too.
 */
function fail(message: string, status: number) {
	return Response.json({ error: message }, { status });
}

/** The operator URL: always /memory-export/{ns}/{crew}; `scope` and `report` are forwarded, and `report` only when exactly "true". */
function upstreamUrl(target: { namespace: string; crew: string; scope: 'crew' | 'moot' }, url: URL): string {
	const query = new URLSearchParams({ scope: target.scope });
	if (url.searchParams.get('report') === 'true') query.set('report', 'true');
	return `${operatorReportBase()}/memory-export/${encodeURIComponent(target.namespace)}/${encodeURIComponent(target.crew)}?${query}`;
}

/** What the request asks for: a crew's scope or the Moot's, through a crew; null when it is not well formed. */
function targetOf(url: URL): { namespace: string; crew: string; scope: 'crew' | 'moot' } | null {
	const scope = url.searchParams.get('scope') ?? 'crew';
	if (scope !== 'moot' && scope !== 'crew') return null;
	const target = tryCrewScope(url.searchParams.get('namespace'), url.searchParams.get('crew'));
	return target ? { ...target, scope } : null;
}

/** The operator's answer passed on as it is, or the error response for a failure. */
async function relay(upstream: Response): Promise<Response> {
	if (!upstream.ok) {
		const detail = (await upstream.text().catch(() => '')).trim();
		return fail(detail || `memory export failed (${upstream.status})`, upstream.status === 400 ? 400 : 502);
	}
	const headers: Record<string, string> = {
		'Content-Type': upstream.headers.get('Content-Type') ?? 'application/octet-stream',
		'Cache-Control': 'no-store'
	};
	const disposition = upstream.headers.get('Content-Disposition');
	if (disposition) headers['Content-Disposition'] = disposition;
	return new Response(Buffer.from(await upstream.arrayBuffer()), { status: 200, headers });
}

export const GET: RequestHandler = async ({ url }) => {
	const scope = targetOf(url);
	if (!scope) return fail('a valid namespace and crew are required, and scope is crew or moot', 400);
	if (url.searchParams.has('allowUnscreened')) return fail('an unscreened export is not available here; use kubectl kmoot', 400);
	const denied = await guardNamespace(scope.namespace);
	if (denied) return denied;
	try {
		return await relay(await internalFetch(upstreamUrl(scope, url), { headers: operatorAuthHeaders() }));
	} catch (e) {
		return fail(`memory export service unreachable: ${e instanceof Error ? e.message : 'fetch failed'}`, 502);
	}
};
