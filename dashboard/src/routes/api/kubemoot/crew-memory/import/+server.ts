import type { RequestHandler } from './$types';
import { tryCrewScope } from '#lib/crewScope.js';
import { callerToken } from '#lib/server/auth/identity.js';
import { internalFetch } from '#lib/server/internal-tls.js';
import { operatorReportBase } from '#lib/server/operator-report.js';
import { guardNamespace } from '#lib/server/scope.js';
import { jsonError } from '#lib/server/json-error.js';

/**
 * Imports an OMPI export into the memory of a crew or of the Moot, as the signed-in person. The
 * operator reads the export, checks every object against the spec, honors its tombstones and the
 * Moot's data rule, and answers the counts (accepted, merged, replaced, refused) with a reason for
 * each refusal. Nothing here reads the format.
 *
 *   POST /api/kubemoot/crew-memory/import?namespace=&crew=[&dryRun=true]
 *       body: the zip an export downloads (or its JSON) -> the crew's scope
 *   POST /api/kubemoot/crew-memory/import?namespace=&crew=&scope=moot[&dryRun=true]
 *       -> the Moot's scope, which every crew of the namespace shares
 *
 * The crew is always named: it is the crew the request comes through, and the operator's route needs
 * one even for the Moot's scope. It acts as the person, never as the dashboard's service account: with
 * no sign-in it answers 401, and the operator authorizes the person's own token (update on the Crew, or
 * on the Moot). A person's own scope is not imported here: the operator cannot write it, and the
 * person's own import goes through the Moot's door. A dry run reads and reports and changes nothing.
 */
const MAX_BODY = 16 << 20;

function targetOf(url: URL): { namespace: string; crew: string; scope: 'crew' | 'moot' } | null {
	const scope = url.searchParams.get('scope') ?? 'crew';
	if (scope !== 'moot' && scope !== 'crew') return null;
	const target = tryCrewScope(url.searchParams.get('namespace'), url.searchParams.get('crew'));
	return target ? { ...target, scope } : null;
}

function upstreamUrl(target: { namespace: string; crew: string; scope: string }, dryRun: boolean): string {
	const path = `${encodeURIComponent(target.namespace)}/${encodeURIComponent(target.crew)}`;
	const query = new URLSearchParams({ scope: target.scope, dryRun: String(dryRun) });
	return `${operatorReportBase()}/memory-import/${path}?${query}`;
}

/** The operator's answer passed on, or the error answer for a failure, in the operator's own words for what is the file's fault. */
async function relay(upstream: Response): Promise<Response> {
	if (upstream.ok) {
		return new Response(await upstream.text(), { status: 200, headers: { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' } });
	}
	const detail = (await upstream.text().catch(() => '')).trim();
	if ([400, 413, 422].includes(upstream.status)) return jsonError(upstream.status, detail || 'the import was refused');
	if (upstream.status === 401 || upstream.status === 403) {
		return jsonError(upstream.status, 'You are not allowed to import memory here: your account needs update on the crew (or on the Moot for its scope).', { denied: true });
	}
	return jsonError(502, detail || `memory import failed (${upstream.status})`);
}

/** The request's body, or the error answer when it is empty or too large. */
async function bodyOf(request: Request): Promise<Uint8Array | Response> {
	// The declared size is checked first, so an oversized body is refused before it is buffered.
	if (Number(request.headers.get('content-length') ?? 0) > MAX_BODY) return jsonError(413, 'the export is larger than 16 MiB');
	const body = new Uint8Array(await request.arrayBuffer());
	if (body.length === 0) return jsonError(400, 'choose an OMPI export to import');
	if (body.length > MAX_BODY) return jsonError(413, 'the export is larger than 16 MiB');
	return body;
}

export const POST: RequestHandler = async ({ url, request }) => {
	const target = targetOf(url);
	if (!target) return jsonError(400, 'a valid namespace and crew are required, and scope is crew or moot');
	const dry = url.searchParams.get('dryRun');
	if (dry !== null && dry !== 'true' && dry !== 'false') return jsonError(400, 'dryRun is true or false');
	const token = callerToken();
	if (!token) return jsonError(401, 'Sign in to import memory.', { signIn: true });
	const denied = await guardNamespace(target.namespace);
	if (denied) return denied;
	const body = await bodyOf(request);
	if (body instanceof Response) return body;
	try {
		return await relay(
			await internalFetch(upstreamUrl(target, dry === 'true'), { method: 'POST', headers: { Authorization: `Bearer ${token.reveal()}` }, body })
		);
	} catch (e) {
		return jsonError(502, `memory import service unreachable: ${e instanceof Error ? e.message : 'fetch failed'}`);
	}
};
