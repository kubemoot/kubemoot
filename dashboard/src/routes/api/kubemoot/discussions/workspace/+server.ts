import type { RequestHandler } from './$types';
import { doorPath, readThroughDoor } from '#lib/server/crew-door.js';
import { gateRequest } from '#lib/server/gateway.js';
import { parseArtifactKey, type ArtifactKey } from '#lib/crewScope.js';

/**
 * GET /api/kubemoot/discussions/workspace?key=...
 *
 * The older /api/kubemoot/discussions/artifact route redirects here for one release.
 *
 * Read-only download of a stored result from the discussion's workspace: a tool result file, or the full agent
 * contribution behind an `[ARTIFACT key=...]` marker in a thread from an earlier release.
 * The object is read through the crew's door (GET /api/v1/discussions/{crew}/workspace?key=) as the
 * signed-in person, at the namespaced, thread-scoped key `{namespace}/{crew}/{threadId}/{agent}/{nnn}-{tool}`;
 * the dashboard holds no NATS credential that could read the object store.
 *
 * The key is VALIDATED to that exact 5-segment shape by parseArtifactKey: no
 * `..`, no leading or trailing slash, a DNS-label namespace, and each other
 * segment a safe `[A-Za-z0-9._-]+`. This rejects path traversal and any crafted
 * key that tries to read outside the discussion-artifact namespace.
 *
 *   200 + the artifact bytes (Content-Disposition attachment) on success
 *   400 when the key is missing or fails the shape guard
 *   404 when the object is absent (TTL-pruned, GC-reaped, or never written), or is not the caller's
 *   401, 403 or 502 as the crew's door answers
 */

/** Build a safe download filename from the validated key: `{agent}-{signal}.txt`. */
function filenameFor(parsed: ArtifactKey): string {
	const signal = parsed.name.split('-')[0] || 'data';
	const safe = `${parsed.agent}-${signal}`.replaceAll(/[^A-Za-z0-9._-]/g, '_');
	return `${safe}.txt`;
}

export const GET: RequestHandler = async ({ url }) => {
	const key = url.searchParams.get('key');
	if (!key) {
		return Response.json({ error: 'key required' }, { status: 400 });
	}
	const parsed = parseArtifactKey(key);
	if (!parsed) {
		return Response.json({ error: 'invalid artifact key' }, { status: 400 });
	}
	const stopped = await gateRequest(parsed.namespace, parsed.crew);
	if (stopped) return stopped;
	const read = await readThroughDoor(parsed.namespace, parsed.crew, doorPath.workspace(parsed.crew, key));
	if (read.kind === 'refused') return read.response;
	if (read.kind === 'absent') {
		return Response.json({ error: 'artifact not found (TTL-pruned, GC-reaped, or never written)' }, { status: 404 });
	}
	const buf = Buffer.from(read.bytes);
	return new Response(buf, {
		status: 200,
		headers: {
			'Content-Type': 'text/plain; charset=utf-8',
			'Content-Disposition': `attachment; filename="${filenameFor(parsed)}"`,
			'Content-Length': String(buf.byteLength),
			'Cache-Control': 'no-store'
		}
	});
};
