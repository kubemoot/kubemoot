import type { RequestHandler } from './$types';
import { isNamespace, tryCrewScope } from '#lib/crewScope.js';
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
 *   GET /api/kubemoot/crew-memory/export?namespace=&scope=moot
 *       -> the same for the Moot's scope, the facts every crew shares (no crew is named)
 *   GET /api/kubemoot/crew-memory/export?namespace=&crew=&report=true
 *       -> JSON selection report: how many facts and which entries were left out
 *          (by shape or opaque id, never their text)
 *
 * Always screened: a fact that holds a credential is left out. The dashboard acts with its
 * own service account, not the viewer's identity, so it offers no unscreened export (that is
 * kmctl, which runs as the caller), and an allowUnscreened parameter is refused here. A person's
 * own scope is not exported here: the operator cannot read it, a person downloads it through the
 * crew's door (crew-memory/person).
 * The operator is called with the dashboard's service account token, which the operator
 * checks. Read-only: it changes nothing, so a read-only dashboard serves it too.
 */
function fail(message: string, status: number) {
	return Response.json({ error: message }, { status });
}

/** The operator URL; `scope` and `report` are forwarded, and `report` only when exactly "true". */
function upstreamUrl(target: { namespace: string; crew: string | null }, url: URL): string {
	const query = new URLSearchParams({ scope: target.crew === null ? 'moot' : 'crew' });
	if (url.searchParams.get('report') === 'true') query.set('report', 'true');
	const ns = encodeURIComponent(target.namespace);
	const path = target.crew === null ? ns : `${ns}/${encodeURIComponent(target.crew)}`;
	return `${operatorReportBase()}/memory-export/${path}?${query}`;
}

/** What the request asks for: the Moot's scope (crew null) or a crew's, or null when it is neither well formed. */
function targetOf(url: URL): { namespace: string; crew: string | null } | null {
	const scopeParam = url.searchParams.get('scope');
	if (scopeParam !== null && scopeParam !== 'moot' && scopeParam !== 'crew') return null;
	if (scopeParam === 'moot') {
		const namespace = url.searchParams.get('namespace');
		return namespace && isNamespace(namespace) && !url.searchParams.has('crew') ? { namespace, crew: null } : null;
	}
	return tryCrewScope(url.searchParams.get('namespace'), url.searchParams.get('crew'));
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
	if (!scope) return fail('a valid namespace and crew are required (scope=moot takes a namespace and no crew)', 400);
	if (url.searchParams.has('allowUnscreened')) return fail('an unscreened export is not available here; use kmctl', 400);
	const denied = await guardNamespace(scope.namespace);
	if (denied) return denied;
	try {
		return await relay(await internalFetch(upstreamUrl(scope, url), { headers: operatorAuthHeaders() }));
	} catch (e) {
		return fail(`memory export service unreachable: ${e instanceof Error ? e.message : 'fetch failed'}`, 502);
	}
};
