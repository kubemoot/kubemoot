// @vitest-environment node
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { BearerToken } from '#lib/server/auth/bearer-token.js';
import { runWithIdentity } from '#lib/server/auth/identity.js';

const mocks = vi.hoisted(() => ({ getCrew: vi.fn(), getMootDoorAddress: vi.fn(async () => '') }));
vi.mock('#lib/server/k8s/kubemoot-crds.js', () => ({ getCrew: mocks.getCrew }));
vi.mock('#lib/server/k8s/moot-door.js', async (original) => ({
	...(await original<typeof import('#lib/server/k8s/moot-door.js')>()),
	getMootDoorAddress: mocks.getMootDoorAddress
}));
vi.mock('#lib/server/scope.js', () => ({ guardNamespace: async () => null }));

import { GET as list } from './[namespace]/[crew]/conversations/+server';
import { GET as turns } from './[namespace]/[crew]/[conversationId]/turns/+server';

const asCaller = <T>(fn: () => T) =>
	runWithIdentity({ kind: 'caller', username: 'u', token: new BearerToken('callers-token'), ended: new AbortController().signal }, fn);
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const params = { namespace: 'team-a', crew: 'alpha' };

let fetchMock: ReturnType<typeof vi.fn>;
beforeEach(() => {
	fetchMock = vi.fn(async () => json({ conversations: [] }));
	vi.stubGlobal('fetch', fetchMock);
	mocks.getCrew.mockReset().mockResolvedValue({});
	mocks.getMootDoorAddress.mockReset().mockResolvedValue('http://moot-door.team-a.svc.cluster.local');
});
afterEach(() => vi.unstubAllGlobals());

const callList = (query = '', headers: Record<string, string> = {}) =>
	asCaller(() => list({ params, url: new URL(`https://d/x${query}`), request: new Request('https://d/', { headers }) } as never)) as Promise<Response>;

describe("GET /api/gateway/{namespace}/{crew}/conversations", () => {
	it("lists the person's own at the Moot door, with the first question the door gives, and no all parameter", async () => {
		fetchMock.mockResolvedValue(json({ conversations: [{ conversationId: 'c-1', question: 'Why?' }] }));
		const res = await callList('?limit=50');
		expect(res.status).toBe(200);
		expect((await res.json()).conversations[0].question).toBe('Why?');
		const [url, init] = fetchMock.mock.calls[0];
		expect(url).toBe('https://moot-door.team-a.svc.cluster.local/api/v1/discussions/alpha?limit=50');
		expect(init.headers.Authorization).toBe('Bearer callers-token');
		expect(init.headers['Kubemoot-Access-Reason']).toBeUndefined();
	});

	it('asks the door for every caller only with a reason, and passes the reason on', async () => {
		await callList('?all=true', { 'Kubemoot-Access-Reason': 'checking a stuck run' });
		const [url, init] = fetchMock.mock.calls[0];
		expect(String(url)).toContain('/api/v1/discussions/alpha?all=true');
		expect(init.headers['Kubemoot-Access-Reason']).toBe('checking a stuck run');
	});

	it('refuses all=true with no reason or a bad one, without calling the door', async () => {
		expect((await callList('?all=true')).status).toBe(400);
		expect((await callList('?all=true', { 'Kubemoot-Access-Reason': '   ' })).status).toBe(400);
		expect((await callList('?all=true', { 'Kubemoot-Access-Reason': 'x'.repeat(201) })).status).toBe(400);
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it("never sends a reason for the person's own list", async () => {
		await callList('', { 'Kubemoot-Access-Reason': 'ignored' });
		expect(fetchMock.mock.calls[0][1].headers['Kubemoot-Access-Reason']).toBeUndefined();
	});

	it("relays the door's 403 for a person without the right, in words, and shows no list", async () => {
		fetchMock.mockResolvedValue(json({ error: 'not found' }, 403));
		const res = await callList('?all=true', { 'Kubemoot-Access-Reason': 'why' });
		expect(res.status).toBe(403);
		expect((await res.json()).error).toContain('You do not have permission');
	});

	it('is a 404 when the door answers not found for a person who may not list every caller', async () => {
		fetchMock.mockResolvedValue(json({ error: 'conversation not found' }, 404));
		expect((await callList('?all=true', { 'Kubemoot-Access-Reason': 'why' })).status).toBe(404);
	});

	it('answers 401 for nobody signed in', async () => {
		const res = (await list({ params, url: new URL('https://d/x'), request: new Request('https://d/') } as never));
		expect(res.status).toBe(401);
	});
});

describe('GET /api/gateway/{namespace}/{crew}/{conversationId}/turns', () => {
	const callTurns = (headers: Record<string, string> = {}) =>
		asCaller(() => turns({ params: { ...params, conversationId: 'c-1' }, request: new Request('https://d/', { headers }) } as never)) as Promise<Response>;

	it("answers the turns as the person, through the door's state", async () => {
		fetchMock.mockResolvedValue(json({ conversationId: 'c-1', state: 'running', turns: [{ threadId: 't-1', question: 'Q?', state: 'running' }] }));
		const res = await callTurns();
		expect(res.status).toBe(200);
		expect(await res.json()).toMatchObject({ conversationId: 'c-1', turns: [{ question: 'Q?', state: 'running' }] });
	});

	it("relays the door's refusal, and rejects a malformed reason before calling it", async () => {
		fetchMock.mockResolvedValue(json({ error: 'not found' }, 403));
		expect((await callTurns()).status).toBe(403);
		fetchMock.mockClear();
		expect((await callTurns({ 'Kubemoot-Access-Reason': '' })).status).toBe(400);
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it('is a 403 with words when the person may not read the Moot that says where the door is', async () => {
		const { MootDoorDenied } = await import('#lib/server/k8s/moot-door.js');
		mocks.getMootDoorAddress.mockRejectedValue(new MootDoorDenied('team-a'));
		expect((await callTurns()).status).toBe(403);
	});

	it('is a 502 when the door cannot be reached', async () => {
		fetchMock.mockRejectedValue(new Error('offline'));
		expect((await callTurns()).status).toBe(502);
	});
});
