// The crew memory import route relays an OMPI export to the operator as the signed-in person.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ listNamespace: vi.fn(), fetch: vi.fn() }));

vi.mock('#lib/server/k8s/client.js', () => ({ getCoreApi: () => ({ listNamespace: mocks.listNamespace }), getServiceAccountCoreApi: () => ({ listNamespace: mocks.listNamespace }) }));
vi.mock('#lib/server/operator-report.js', async (original) => ({
	...(await original<typeof import('#lib/server/operator-report.js')>()),
	operatorReportBase: () => 'http://operator.test:8082'
}));

import { BearerToken } from '#lib/server/auth/bearer-token.js';
import { runWithIdentity } from '#lib/server/auth/identity.js';
import { resetScopeCache } from '#lib/server/scope.js';
import { POST } from './kubemoot/crew-memory/import/+server';

type Call = (event: unknown) => Response | Promise<Response>;
const post = (query: string, body: BodyInit | null = 'PK-zip', identity: 'caller' | 'anonymous' = 'caller') => {
	const event = {
		url: new URL(`https://dashboard/api/kubemoot/crew-memory/import?${query}`),
		request: new Request('https://dashboard/x', { method: 'POST', body })
	};
	const who =
		identity === 'caller'
			? ({ kind: 'caller', username: 'u', token: new BearerToken('callers-token'), ended: new AbortController().signal } as const)
			: ({ kind: 'anonymous' } as const);
	return runWithIdentity(who, () => (POST as unknown as Call)(event));
};
const report = { counts: { accepted: 1, merged: 0, replaced: 0, refused: 0, tombstones: 0 }, results: [] };

beforeEach(() => {
	resetScopeCache();
	mocks.fetch.mockReset();
	vi.stubGlobal('fetch', mocks.fetch);
});
afterEach(() => vi.unstubAllGlobals());

describe('crew memory import route', () => {
	it("sends the file to the operator with the person's own token and relays the counts", async () => {
		mocks.fetch.mockResolvedValue(new Response(JSON.stringify(report)));
		const res = await post('namespace=pilot&crew=c&dryRun=true');
		expect(res.status).toBe(200);
		expect(await res.json()).toEqual(report);
		const [url, init] = mocks.fetch.mock.calls[0];
		expect(url).toBe('http://operator.test:8082/memory-import/pilot/c?scope=crew&dryRun=true');
		expect(init.method).toBe('POST');
		expect(init.headers).toEqual({ Authorization: 'Bearer callers-token' });
		expect(new TextDecoder().decode(init.body)).toBe('PK-zip');
	});

	it("asks for the Moot's scope through the crew the request comes through, as the operator's route needs", async () => {
		mocks.fetch.mockResolvedValue(new Response(JSON.stringify(report)));
		expect((await post('namespace=pilot&crew=c&scope=moot')).status).toBe(200);
		expect(mocks.fetch.mock.calls[0][0]).toBe('http://operator.test:8082/memory-import/pilot/c?scope=moot&dryRun=false');
	});

	it('refuses a malformed request before the operator is asked', async () => {
		for (const query of ['namespace=pilot&scope=moot', 'namespace=pilot&crew=c&scope=person', 'scope=moot', 'namespace=pilot&crew=c&dryRun=maybe']) {
			expect((await post(query)).status).toBe(400);
		}
		expect((await post('namespace=pilot&crew=c', '')).status).toBe(400);
		expect(mocks.fetch).not.toHaveBeenCalled();
	});

	it('refuses a body its headers declare too large before buffering it', async () => {
		const event = {
			url: new URL('https://dashboard/api/kubemoot/crew-memory/import?namespace=pilot&crew=c'),
			request: new Request('https://dashboard/x', { method: 'POST', body: 'PK', headers: { 'content-length': String(17 << 20) } })
		};
		const who = { kind: 'caller', username: 'u', token: new BearerToken('callers-token'), ended: new AbortController().signal } as const;
		const res = await runWithIdentity(who, () => (POST as unknown as Call)(event));
		expect(res.status).toBe(413);
		expect(mocks.fetch).not.toHaveBeenCalled();
	});

	it('acts only as a signed-in person, never as the dashboard', async () => {
		const res = await post('namespace=pilot&crew=c', 'PK', 'anonymous');
		expect(res.status).toBe(401);
		expect(mocks.fetch).not.toHaveBeenCalled();
	});

	it('says what the operator says about a file it cannot read, and explains a refusal of access', async () => {
		mocks.fetch.mockResolvedValueOnce(new Response('not an OMPI export', { status: 400 }));
		const bad = await post('namespace=pilot&crew=c');
		expect(bad.status).toBe(400);
		expect((await bad.json()).error).toBe('not an OMPI export');
		mocks.fetch.mockResolvedValueOnce(new Response('forbidden', { status: 403 }));
		const denied = await post('namespace=pilot&crew=c');
		expect(denied.status).toBe(403);
		expect((await denied.json()).error).toContain('update on the crew');
	});

	it('answers 502 when the operator cannot be reached, without the cause of a failed store', async () => {
		mocks.fetch.mockRejectedValueOnce(new Error('connect ECONNREFUSED'));
		expect((await post('namespace=pilot&crew=c')).status).toBe(502);
		mocks.fetch.mockResolvedValueOnce(new Response('crew memory is not reachable', { status: 502 }));
		expect((await post('namespace=pilot&crew=c')).status).toBe(502);
	});
});
