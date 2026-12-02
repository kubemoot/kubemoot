// Behaviour of the namespace scope on real routes, with the cluster and NATS faked.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({
	listNamespace: vi.fn(),
	listAgents: vi.fn(),
	getAgent: vi.fn(),
	listCrewNamespaces: vi.fn(),
	getNatsConnection: vi.fn(),
	getCrew: vi.fn(),
	getCrewFitnessSuite: vi.fn(),
	fetch: vi.fn(),
	crdWatchResponse: vi.fn()
}));

vi.mock('#lib/server/k8s/client.js', () => ({ getCoreApi: () => ({ listNamespace: mocks.listNamespace }), getServiceAccountCoreApi: () => ({ listNamespace: mocks.listNamespace }) }));
vi.mock('#lib/server/k8s/index.js', () => ({
	listAgents: mocks.listAgents,
	getAgent: mocks.getAgent,
	listCrewNamespaces: mocks.listCrewNamespaces,
	getCrewFitnessSuite: mocks.getCrewFitnessSuite
}));
vi.mock('#lib/server/k8s/kubemoot-crds.js', () => ({ getCrew: mocks.getCrew, GROUP: 'kubemoot.ai', VERSION: 'v1alpha1' }));
// A namespace with no Moot: each crew's own gateway serves it.
vi.mock('#lib/server/k8s/moot-door.js', async (original) => ({
	...(await original<typeof import('#lib/server/k8s/moot-door.js')>()),
	getMootDoorAddress: async () => ''
}));
vi.mock('#lib/server/k8s/watch-sse.js', () => ({
	crdWatchResponse: mocks.crdWatchResponse,
	isWatchableCrd: () => true
}));
vi.mock('#lib/server/nats-client.js', () => ({
	getNatsConnection: mocks.getNatsConnection,
	sc: new (class {
		encode = (s: string) => new TextEncoder().encode(s);
		decode = (b: Uint8Array) => new TextDecoder().decode(b);
	})()
}));

import { BearerToken } from '#lib/server/auth/bearer-token.js';
import { runWithIdentity } from '#lib/server/auth/identity.js';
import { resetScopeCache } from '#lib/server/scope.js';
import { GET as agentsGET } from './kubemoot/agents/+server';
import { GET as agentGET } from './kubemoot/agents/[name]/+server';
import { GET as artifactGET } from './kubemoot/discussions/workspace/+server';
import { GET as oldArtifactGET } from './kubemoot/discussions/artifact/+server';
import { GET as watchGET } from './kubemoot/watch/[plural]/+server';
import { GET as subscribeGET } from './nats/subscribe/+server';
import { GET as namespacesGET } from './namespaces/+server';
import { GET as scoresGET } from './kubemoot/crewfitnesssuites/[namespace]/[name]/scores/+server';
import { GET as transcriptGET } from './kubemoot/crewfitnesssuites/[namespace]/[name]/transcript/+server';

type Call = (event: any) => Response | Promise<Response>;
const call = (handler: unknown, event: Record<string, unknown>) => (handler as Call)(event);
/** Runs a route as a signed-in person, whose token the crew's door is called with. */
const asCaller = (handler: unknown, event: Record<string, unknown>) =>
	runWithIdentity({ kind: 'caller', username: 'u', token: new BearerToken('callers-token'), ended: new AbortController().signal }, () => call(handler, event));
const BASE = 'https://dashboard';
const urlOf = (path: string) => new URL(`${BASE}${path}`);

function agentList(...namespaces: string[]) {
	return {
		apiVersion: 'v1',
		kind: 'AgentList',
		metadata: {},
		items: namespaces.map((namespace, i) => ({ metadata: { name: `agent-${i}`, namespace } }))
	};
}

beforeEach(() => {
	resetScopeCache();
	for (const m of Object.values(mocks)) m.mockReset();
	mocks.listNamespace.mockResolvedValue({ items: [{ metadata: { name: 'team-a' } }, { metadata: { name: 'team-b' } }] });
	mocks.getCrew.mockResolvedValue({});
	vi.stubGlobal('fetch', mocks.fetch);
});

afterEach(() => {
	vi.unstubAllGlobals();
	vi.unstubAllEnvs();
});

describe('scoped dashboard', () => {
	beforeEach(() => {
		vi.stubEnv('KUBEMOOT_DASHBOARD_NAMESPACE_SELECTOR', 'kubemoot.ai/workshop-team=true');
	});

	it('lists only in-scope agents across all namespaces', async () => {
		mocks.listAgents.mockResolvedValue(agentList('team-a', 'kubemoot', 'team-b', 'default'));
		const body = await (await call(agentsGET, { url: urlOf('/api/kubemoot/agents?namespace=') })).json();
		expect(body.items.map((i: { metadata: { namespace: string } }) => i.metadata.namespace)).toEqual(['team-a', 'team-b']);
	});

	it('lists nothing for a namespace outside the scope, and never asks the cluster', async () => {
		const body = await (await call(agentsGET, { url: urlOf('/api/kubemoot/agents') })).json();
		expect(body.items).toEqual([]);
		expect(mocks.listAgents).not.toHaveBeenCalled();
	});

	it('answers 404 for a get outside the scope and serves one inside it', async () => {
		mocks.getAgent.mockResolvedValue({ metadata: { name: 'x' } });
		const out = await call(agentGET, { params: { name: 'x' }, url: urlOf('/api/kubemoot/agents/x?namespace=kubemoot') });
		expect(out.status).toBe(404);
		expect(mocks.getAgent).not.toHaveBeenCalled();
		const inside = await call(agentGET, { params: { name: 'x' }, url: urlOf('/api/kubemoot/agents/x?namespace=team-a') });
		expect(inside.status).toBe(200);
	});

	it('lists only in-scope crew namespaces for the selector', async () => {
		mocks.listCrewNamespaces.mockResolvedValue([
			{ namespace: 'team-a', crew: 'c', displayName: 'C' },
			{ namespace: 'homelab-pilot', crew: 'p', displayName: 'P' }
		]);
		const body = await (await call(namespacesGET, {})).json();
		expect(body.crews.map((c: { namespace: string }) => c.namespace)).toEqual(['team-a']);
	});

	describe('watch', () => {
		it('refuses a watch on a namespace outside the scope', async () => {
			const res = await call(watchGET, { params: { plural: 'agents' }, url: urlOf('/api/kubemoot/watch/agents?namespace=kubemoot') });
			expect(res.status).toBe(404);
			expect(mocks.crdWatchResponse).not.toHaveBeenCalled();
		});

		it('filters an all-namespaces watch event by event', async () => {
			mocks.crdWatchResponse.mockReturnValue(new Response('stream'));
			await call(watchGET, { params: { plural: 'agents' }, url: urlOf('/api/kubemoot/watch/agents?namespace=') });
			const accept = mocks.crdWatchResponse.mock.calls[0][2] as (o: unknown) => boolean;
			expect(accept({ metadata: { namespace: 'team-a' } })).toBe(true);
			expect(accept({ metadata: { namespace: 'kubemoot' } })).toBe(false);
		});

		it('lets an infrastructure kind watch the operator namespace', async () => {
			mocks.crdWatchResponse.mockReturnValue(new Response('stream'));
			const res = await call(watchGET, { params: { plural: 'modelservers' }, url: urlOf('/api/kubemoot/watch/modelservers?namespace=kubemoot') });
			expect(res.status).toBe(200);
		});
	});

	describe('discussion artifacts and fitness data', () => {
		it('refuses an artifact keyed by a namespace outside the scope without reading it', async () => {
			const res = await asCaller(artifactGET, { url: urlOf('/api/kubemoot/discussions/workspace?key=kubemoot/crew/t1/agent/finding-1') });
			expect(res.status).toBe(404);
			expect(mocks.fetch).not.toHaveBeenCalled();
		});

		it('serves an artifact of an in-scope namespace', async () => {
			mocks.fetch.mockResolvedValue(new Response('full text'));
			const res = await asCaller(artifactGET, { url: urlOf('/api/kubemoot/discussions/workspace?key=team-a/crew/t1/agent/finding-1') });
			expect(res.status).toBe(200);
			expect(await res.text()).toBe('full text');
			expect(mocks.fetch.mock.calls[0][0]).toContain('/api/v1/discussions/crew/workspace?key=team-a%2Fcrew%2Ft1%2Fagent%2Ffinding-1');
		});

		it('sends the older artifact route to the workspace route with a deprecation header', async () => {
			const res = await call(oldArtifactGET, { url: urlOf('/api/kubemoot/discussions/artifact?key=team-a/crew/t1/agent/finding-1') });
			expect(res.status).toBe(308);
			expect(res.headers.get('Location')).toBe('/api/kubemoot/discussions/workspace?key=team-a/crew/t1/agent/finding-1');
			expect(res.headers.get('Deprecation')).toBe('true');
			expect(res.headers.get('Cache-Control')).toBe('no-store');
			expect(mocks.fetch).not.toHaveBeenCalled();
		});

		it('logs the older route as deprecated once per process', async () => {
			vi.resetModules();
			const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
			const { GET: fresh } = await import('./kubemoot/discussions/artifact/+server');
			const event = { url: urlOf('/api/kubemoot/discussions/artifact?key=team-a/crew/t1/agent/finding-1') };
			await call(fresh, event);
			await call(fresh, event);
			expect(warn).toHaveBeenCalledTimes(1);
			warn.mockRestore();
		});

		it('still reports a malformed key as 400 first', async () => {
			const res = await call(artifactGET, { url: urlOf('/api/kubemoot/discussions/workspace?key=../etc') });
			expect(res.status).toBe(400);
		});

		it('refuses fitness scores and transcripts of a namespace outside the scope', async () => {
			const params = { namespace: 'kubemoot', name: 'suite' };
			expect((await asCaller(scoresGET, { params })).status).toBe(404);
			expect((await asCaller(transcriptGET, { params, url: urlOf('/x?key=kubemoot/suite/r.json') })).status).toBe(404);
			expect(mocks.getCrewFitnessSuite).not.toHaveBeenCalled();
			expect(mocks.fetch).not.toHaveBeenCalled();
		});
	});

	describe('NATS', () => {
		it('refuses to subscribe outside discussion and chat subjects', async () => {
			for (const subject of ['kubemoot.>', '>', 'kubemoot.quality.>', 'kubemoot.discuss.kubemoot.>']) {
				const res = await call(subscribeGET, { url: urlOf(`/api/nats/subscribe?subject=${encodeURIComponent(subject)}`) });
				expect(res.status, subject).toBe(403);
			}
			expect(mocks.getNatsConnection).not.toHaveBeenCalled();
		});

		it('relays only in-scope messages of a wildcard subscription', async () => {
			const messages = [
				{ subject: 'from.kubemoot.kubemoot.chat.kubemoot.admin', data: new TextEncoder().encode('hidden') },
				{ subject: 'from.team-a.kubemoot.chat.team-a.admin', data: new TextEncoder().encode('shown') }
			];
			let release: () => void = () => {};
			const stopped = new Promise<void>((r) => (release = r));
			const sub = {
				unsubscribe: vi.fn(() => release()),
				async *[Symbol.asyncIterator]() {
					yield* messages;
					await stopped;
				}
			};
			mocks.getNatsConnection.mockResolvedValue({ subscribe: () => sub });
			const res = await call(subscribeGET, { url: urlOf('/api/nats/subscribe?subject=kubemoot.chat.>') });
			const reader = (res.body as ReadableStream<Uint8Array>).getReader();
			const decoder = new TextDecoder();
			const read = async () => JSON.parse(decoder.decode((await reader.read()).value).replace(/^data: /, ''));
			expect(await read()).toMatchObject({ type: 'connected' });
			expect(await read()).toMatchObject({ type: 'message', subject: 'kubemoot.chat.team-a.admin', data: 'shown' });
			await reader.cancel();
			expect(sub.unsubscribe).toHaveBeenCalled();
		});
	});
});

describe('unscoped dashboard', () => {
	it('lists every namespace and fetches the namespace it was asked for', async () => {
		mocks.listAgents.mockResolvedValue(agentList('team-a', 'kubemoot'));
		const body = await (await call(agentsGET, { url: urlOf('/api/kubemoot/agents?namespace=') })).json();
		expect(body.items).toHaveLength(2);
		expect(mocks.listAgents).toHaveBeenCalledWith('');
		expect(mocks.listNamespace).not.toHaveBeenCalled();
	});

	it('serves any live-feed subscription', async () => {
		mocks.getNatsConnection.mockResolvedValue({ subscribe: () => ({ unsubscribe: vi.fn(), async *[Symbol.asyncIterator]() {} }) });
		const sub = await call(subscribeGET, { url: urlOf('/api/nats/subscribe') });
		expect(sub.status).toBe(200);
	});
});
