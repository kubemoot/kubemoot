// Route coverage, so a route added later cannot slip past either rule:
//   - the dashboard is read-only: no route under src/routes/api exports a handler that
//     changes state, every former write route is gone, and the server hook refuses any
//     non-GET method with 405;
//   - every route file either uses the shared scope helper (#lib/server/scope) or
//     is listed below as cluster-scoped on purpose, with the reason.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it, vi } from 'vitest';
import { handle } from '../../hooks.server';
import { createSession } from '#lib/server/auth/session.js';

const modules = import.meta.glob<Record<string, unknown>>('./**/+server.ts', { eager: true });
const sources = import.meta.glob<string>('./**/+server.ts', {
	eager: true,
	query: '?raw',
	import: 'default'
});

const WRITE_EXPORTS = ['POST', 'PUT', 'PATCH', 'DELETE', 'fallback'];

/**
 * The only API writes: asking a crew, and stopping, pausing, resuming or deleting its
 * conversations, all through the crew's gateway as the signed-in person; and deleting a crew or a
 * fitness run, as the signed-in person, leaving the cleanup to the operator's finalizer; and importing an OMPI export
 * into a crew's or the Moot's memory, as the signed-in person, which the operator authorizes (the hook lists them too).
 */
const ALLOWED_WRITES = [
	'DELETE ./gateway/[namespace]/[crew]/[conversationId]/+server.ts',
	'POST ./gateway/[namespace]/[crew]/[conversationId]/[control]/+server.ts',
	'POST ./gateway/[namespace]/[crew]/ask/+server.ts',
	'POST ./kubemoot/crew-memory/import/+server.ts',
	'DELETE ./kubemoot/crewfitnesssuites/[namespace]/[name]/+server.ts',
	'DELETE ./kubemoot/crews/[name]/+server.ts'
];

/** Routes that do not use the scope helper, and why that is correct. */
const CLUSTER_SCOPED: Record<string, string> = {
	'./health/+server.ts': 'liveness of the dashboard and API server connection; no namespaced data',
	'./version/+server.ts': 'the dashboard build version',
	'./nodes/+server.ts': 'nodes are cluster-scoped infrastructure; attendees can read them with kubectl',
	'./nodes/[name]/+server.ts': 'one node with its use and pods, read with the caller token so the caller RBAC decides what pods they see; nodes are cluster-scoped',
	'./node-usage/+server.ts': 'node CPU and memory use and pod counts, read with the caller token; nodes are cluster-scoped',
	'./accelerator-use/+server.ts': 'node accelerator busy and memory from the metrics source, filtered to the nodes the caller can list with their own token; nodes are cluster-scoped',
	'./kubemoot/config/+server.ts': 'KubemootConfig is a cluster-scoped singleton (image versions, defaults)',
	'./kubemoot/componentstatuses/+server.ts': 'operator control-plane health: name, healthy, message',
	'./kubemoot/system-info/+server.ts': 'operator version and uptime',
	'./kubemoot/operator/+server.ts': 'the operator Deployment, its pods and lease, and the Kubemoot CRDs, read with the caller token; all in the operator namespace or cluster-scoped',
	'./nats/crews/+server.ts': 'a fixed answer that the view is available through the crew door only; reads nothing',
	'./nats/history/+server.ts': 'a fixed answer that stored history is available through the crew door only; reads nothing',
	'./nats/kv/+server.ts': 'a fixed answer that the view is available through the crew door only; reads nothing',
	'./nats/stream/+server.ts': 'a fixed answer that a replay is available through the crew door only; reads nothing',
	'./nats/config/+server.ts': 'whether NATS is configured; no subjects or data',
	'./kubemoot/discussions/artifact/+server.ts': 'redirects to the workspace route, which applies the scope',
	'./namespaces/+server.ts': 'lists the readable namespaces itself, one at a time with the caller token, within the instance scope and the caller rights (k8s/readable.ts)',
	'./moots/+server.ts': 'lists the Moots of the readable namespaces itself, one at a time with the caller token, within the instance scope and the caller rights (k8s/readable.ts)',
};

/** Every write route the dashboard once had: the file and the method it served. */
const FORMER_WRITE_ROUTES = [
	['POST', './nats/publish/+server.ts', '/nats/publish'],
	['POST', './nats/purge/+server.ts', '/nats/purge'],
	['POST', './kubemoot/crew-memory/+server.ts', '/kubemoot/crew-memory'],
	['DELETE', './kubemoot/crew-memory/+server.ts', '/kubemoot/crew-memory'],
	['POST', './discussions/pin/+server.ts', '/discussions/pin'],
	['DELETE', './discussions/pin/+server.ts', '/discussions/pin'],
	['POST', './kubemoot/modelservers/[name]/load/+server.ts', '/kubemoot/modelservers/x/load'],
	['POST', './kubemoot/modelservers/[name]/unload/+server.ts', '/kubemoot/modelservers/x/unload'],
	['POST', './kubemoot/modelservers/[name]/delete/+server.ts', '/kubemoot/modelservers/x/delete'],
	['PATCH', './kubemoot/crewfitnesssuites/[namespace]/[name]/+server.ts', '/kubemoot/crewfitnesssuites/ns/x'],
	['PATCH', './kubemoot/mcpserverreports/[name]/+server.ts', '/kubemoot/mcpserverreports/x']
] as const;

function writeHandlers(): { file: string; method: string }[] {
	return Object.entries(modules).flatMap(([file, mod]) =>
		WRITE_EXPORTS.filter((name) => name in mod).map((method) => ({ file, method }))
	);
}

// A signed-in visitor: the hook is what refuses writes, so the cases below test it as one.
const sessionId = createSession('tester', 'test-token', Date.now() + 60_000);

function eventFor(method: string, path = '/dashboard/api/anything') {
	return {
		request: new Request(`https://dashboard${path}`, { method, headers: { origin: 'https://dashboard' } }),
		url: new URL(`https://dashboard${path}`),
		cookies: { get: () => sessionId, delete: () => undefined },
		locals: {}
	} as unknown as Parameters<typeof handle>[0]['event'];
}

async function run(method: string, path?: string) {
	const resolve = vi.fn(async () => new Response('route ran'));
	const response = await handle({ event: eventFor(method, path), resolve });
	return { response, resolve };
}

describe('route enumeration', () => {
	it('finds the route files', () => {
		expect(Object.keys(modules).length).toBeGreaterThan(30);
	});

	it('finds no route that exports a write handler but the allowed writes', () => {
		expect(writeHandlers().map((h) => `${h.method} ${h.file}`)).toEqual(ALLOWED_WRITES);
	});
});

describe('former write routes', () => {
	it.each(FORMER_WRITE_ROUTES)('%s %s no longer exists as a handler', (method, file) => {
		expect(modules[file] === undefined || !(method in modules[file])).toBe(true);
	});

	it.each(FORMER_WRITE_ROUTES)('%s %s is refused with 405 before any route runs', async (method, _file, path) => {
		const { response, resolve } = await run(method, `/dashboard/api${path}`);
		expect(response.status).toBe(405);
		expect(response.headers.get('Allow')).toBe('GET, HEAD, OPTIONS');
		expect(await response.json()).toMatchObject({ readOnly: true, error: expect.stringContaining('read-only') });
		expect(resolve).not.toHaveBeenCalled();
	});
});

describe('read-only hook', () => {
	it.each(['POST', 'PUT', 'PATCH', 'DELETE', 'CUSTOM'])('refuses %s on any path', async (method) => {
		const { response, resolve } = await run(method, '/dashboard/discussions');
		expect(response.status).toBe(405);
		expect(resolve).not.toHaveBeenCalled();
	});

	it.each(['GET', 'HEAD', 'OPTIONS'])('lets %s through to the route', async (method) => {
		const { response, resolve } = await run(method);
		expect(response.status).toBe(200);
		expect(resolve).toHaveBeenCalledOnce();
	});
});

describe('namespace scope coverage', () => {
	it('every route uses the scope helper or is cluster-scoped on purpose', () => {
		const unguarded = Object.entries(sources)
			.filter(([file, text]) => !text.includes('#lib/server/scope.js') && !text.includes('#lib/server/kind-routes.js') && !text.includes('gateRequest(') && !text.includes('suiteDoor(') && !(file in CLUSTER_SCOPED))
			.map(([file]) => file);
		expect(unguarded, 'use #lib/server/scope.js in these routes, or list them in CLUSTER_SCOPED with a reason').toEqual([]);
	});

	it('has the kind routes, which many thin route files use, guard by the scope helper', () => {
		const kindRoutes = readFileSync(join(process.cwd(), 'src/lib/server/kind-routes.ts'), 'utf8');
		expect(kindRoutes).toContain('#lib/server/scope.js');
		expect(kindRoutes).toContain('guardNamespace(');
		expect(kindRoutes).toContain('scopeList(');
	});

	it('lists no cluster-scoped route that is gone or already uses the helper', () => {
		for (const file of Object.keys(CLUSTER_SCOPED)) {
			expect(sources[file], `${file} no longer exists`).toBeDefined();
			expect(sources[file], `${file} uses the scope helper; drop it from CLUSTER_SCOPED`).not.toContain(
				'#lib/server/scope.js'
			);
		}
	});

	it('gives every cluster-scoped route a reason', () => {
		for (const reason of Object.values(CLUSTER_SCOPED)) expect(reason.length).toBeGreaterThan(10);
	});
});
