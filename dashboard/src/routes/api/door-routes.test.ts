// The routes that read a crew's stored data through the crew's door, as the signed-in person.
import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ getCrew: vi.fn(), getCrewFitnessSuite: vi.fn(), fetch: vi.fn(), listNamespace: vi.fn() }));
vi.mock('#lib/server/k8s/client.js', () => ({ getCoreApi: () => ({}), getServiceAccountCoreApi: () => ({ listNamespace: mocks.listNamespace }) }));
vi.mock('#lib/server/k8s/kubemoot-crds.js', () => ({ getCrew: mocks.getCrew, GROUP: 'kubemoot.ai', VERSION: 'v1alpha1' }));
// The door is always the Moot's, at its Service in the crew's namespace.
vi.mock('#lib/server/k8s/moot-door.js', async (original) => ({
	...(await original<typeof import('#lib/server/k8s/moot-door.js')>()),
	getMootDoorAddress: async () => ''
}));
vi.mock('#lib/server/k8s/index.js', () => ({ getCrewFitnessSuite: mocks.getCrewFitnessSuite }));

import { BearerToken } from '#lib/server/auth/bearer-token.js';
import { runWithIdentity } from '#lib/server/auth/identity.js';
import { GET as memoryGET } from './kubemoot/crew-memory/+server';
import { GET as personGET } from './kubemoot/crew-memory/person/+server';
import { GET as scoresGET } from './kubemoot/crewfitnesssuites/[namespace]/[name]/scores/+server';
import { GET as iterationsGET } from './kubemoot/crewfitnesssuites/[namespace]/[name]/iterations/+server';
import { GET as transcriptGET } from './kubemoot/crewfitnesssuites/[namespace]/[name]/transcript/+server';

type Call = (event: unknown) => Promise<Response>;
const asCaller = (handler: unknown, event: Record<string, unknown>) =>
	runWithIdentity({ kind: 'caller', username: 'u', token: new BearerToken('callers-token'), ended: new AbortController().signal }, () =>
		(handler as Call)(event)
	);
const anonymous = (handler: unknown, event: Record<string, unknown>) => runWithIdentity({ kind: 'anonymous' }, () => (handler as Call)(event));
const urlOf = (path: string) => new URL(`https://dashboard${path}`);
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

beforeEach(() => {
	for (const m of Object.values(mocks)) m.mockReset();
	mocks.getCrew.mockResolvedValue({});
	vi.stubGlobal('fetch', mocks.fetch);
});
afterEach(() => vi.unstubAllGlobals());

describe('GET /api/kubemoot/crew-memory/person', () => {
	const path = '/api/kubemoot/crew-memory/person?crew=pilot&namespace=team-a';

	it("downloads the caller's own facts from the door's person export as a JSON file", async () => {
		mocks.fetch.mockResolvedValue(json({ facts: [{ id: 'a/b', text: 'mine' }] }));
		const res = await asCaller(personGET, { url: urlOf(path) });
		expect(res.status).toBe(200);
		expect(res.headers.get('Content-Disposition')).toContain('my-memory.json');
		expect(res.headers.get('Cache-Control')).toBe('no-store');
		expect(await res.json()).toEqual({ facts: [{ id: 'a/b', text: 'mine' }] });
		const [url, init] = mocks.fetch.mock.calls[0];
		expect(url).toContain('/api/v1/memory/person/export');
		expect(init.headers.Authorization).toBe('Bearer callers-token');
	});

	it.each(['/api/kubemoot/crew-memory/person?namespace=team-a', '/api/kubemoot/crew-memory/person?crew=pilot', '/api/kubemoot/crew-memory/person?crew=P%20x&namespace=team-a'])(
		'refuses %s with 400 and calls no door',
		async (bad) => {
			expect((await asCaller(personGET, { url: urlOf(bad) })).status).toBe(400);
			expect(mocks.fetch).not.toHaveBeenCalled();
		}
	);

	it("relays the door's refusal, and asks nobody who is not signed in", async () => {
		mocks.fetch.mockResolvedValue(json({ error: 'not a person' }, 403));
		expect((await asCaller(personGET, { url: urlOf(path) })).status).toBe(403);
		mocks.fetch.mockClear();
		expect((await anonymous(personGET, { url: urlOf(path) })).status).toBe(401);
		expect(mocks.fetch).not.toHaveBeenCalled();
	});
});

describe('GET /api/kubemoot/crew-memory', () => {
	const fact = { topic: 'ports', key: 'api', value: '8080', learnedBy: 'scout', learnedAt: '2026-12-01T00:00:00Z' };

	it("reads the crew's facts through its door with the caller's token", async () => {
		mocks.fetch.mockResolvedValue(json({ facts: [fact, 'junk'] }));
		const res = await asCaller(memoryGET, { url: urlOf('/api/kubemoot/crew-memory?crew=pilot&namespace=team-a') });
		expect(res.status).toBe(200);
		expect(await res.json()).toEqual({
			namespace: 'team-a',
			crew: 'pilot',
			facts: [{ namespace: 'team-a', crew: 'pilot', scope: 'crew', ...fact, usedAt: fact.learnedAt }]
		});
		const [url, init] = mocks.fetch.mock.calls[0];
		expect(url).toContain('moot-door.team-a.svc');
		expect(url).not.toContain('-discussion.');
		expect(url).toContain('/api/v1/discussions/pilot/memory');
		expect(init.headers.Authorization).toBe('Bearer callers-token');
	});

	it("keeps the scope of each fact: the Moot's belongs to no crew, a person's stays a person's", async () => {
		mocks.fetch.mockResolvedValue(json({ facts: [{ ...fact, scope: 'moot' }, { ...fact, key: 'p', scope: 'person' }, { ...fact, key: 'x', scope: 'bogus' }] }));
		const res = await asCaller(memoryGET, { url: urlOf('/api/kubemoot/crew-memory?crew=pilot&namespace=team-a') });
		const facts = (await res.json()).facts as { scope: string; crew: string }[];
		expect(facts.map((f) => [f.scope, f.crew])).toEqual([['moot', ''], ['person', 'pilot'], ['crew', 'pilot']]);
	});

	it.each([
		['crew is required', '/api/kubemoot/crew-memory?namespace=team-a'],
		['namespace is required', '/api/kubemoot/crew-memory?crew=pilot'],
		['invalid namespace or crew', '/api/kubemoot/crew-memory?crew=Pilot%20X&namespace=team-a'],
		['invalid namespace or crew', '/api/kubemoot/crew-memory?crew=pilot&namespace=a..b']
	])('refuses %s with 400 and calls no door', async (message, path) => {
		const res = await asCaller(memoryGET, { url: urlOf(path) });
		expect(res.status).toBe(400);
		expect((await res.json()).error).toContain(message);
		expect(mocks.fetch).not.toHaveBeenCalled();
	});

	it("relays the door's refusal with its status, and asks nobody who is not signed in", async () => {
		mocks.fetch.mockResolvedValue(json({ error: 'not yours' }, 403));
		expect((await asCaller(memoryGET, { url: urlOf('/api/kubemoot/crew-memory?crew=pilot&namespace=team-a') })).status).toBe(403);
		mocks.fetch.mockClear();
		expect((await anonymous(memoryGET, { url: urlOf('/api/kubemoot/crew-memory?crew=pilot&namespace=team-a') })).status).toBe(401);
		expect(mocks.fetch).not.toHaveBeenCalled();
	});

	it('answers 502 when the door cannot be reached', async () => {
		mocks.fetch.mockRejectedValue(new Error('down'));
		expect((await asCaller(memoryGET, { url: urlOf('/api/kubemoot/crew-memory?crew=pilot&namespace=team-a') })).status).toBe(502);
	});
});

describe('fitness artifacts through the door of the crew the suite measures', () => {
	const params = { namespace: 'team-a', name: 'suite' };
	beforeEach(() => {
		mocks.getCrewFitnessSuite.mockResolvedValue({
			spec: { crewRef: 'pilot', iterations: 2, scripts: [{ testRef: 'first' }, { testRef: 'second' }] },
			status: { runId: 'run1' }
		});
	});

	it('reads the v2 scores by key, and falls back to v1', async () => {
		mocks.fetch.mockResolvedValueOnce(json({ scores: { a: 100 }, reasons: { a: 'ok' }, complete: true }));
		const v2 = await (await asCaller(scoresGET, { params })).json();
		expect(v2).toEqual({ scores: { a: 100 }, reasons: { a: 'ok' }, complete: true, judged: 1 });
		const first = new URL(mocks.fetch.mock.calls[0][0]);
		expect(first.pathname).toBe('/api/v1/discussions/pilot/fitness-artifact');
		expect(first.searchParams.get('key')).toBe('team-a/suite/run1/deferred-scores-v2.json');

		mocks.fetch.mockReset();
		mocks.fetch.mockResolvedValueOnce(json({}, 404)).mockResolvedValueOnce(json({ a: 50 }));
		expect(await (await asCaller(scoresGET, { params })).json()).toEqual({ scores: { a: 50 }, complete: true, judged: 1 });

		mocks.fetch.mockReset();
		mocks.fetch.mockResolvedValue(json({}, 404));
		expect(await (await asCaller(scoresGET, { params })).json()).toEqual({ scores: {}, complete: false, judged: 0 });
	});

	it('gives no scores for a suite with no run yet, and reads nothing', async () => {
		mocks.getCrewFitnessSuite.mockResolvedValue({ spec: { crewRef: 'pilot', iterations: 1, scripts: [] }, status: {} });
		expect(await (await asCaller(scoresGET, { params })).json()).toEqual({ scores: {}, complete: false, judged: 0 });
		expect(mocks.fetch).not.toHaveBeenCalled();
	});

	it('lists the iterations that exist, as rows, skipping a transcript that is absent', async () => {
		mocks.fetch.mockImplementation(async (url: string) => {
			const key = new URL(url).searchParams.get('key') ?? '';
			if (key.endsWith('s1-i2.json')) return json({}, 404);
			return json({ assertions: [{ passed: true }, { passed: key.endsWith('s0-i1.json') }], durationMs: 5 });
		});
		const body = await (await asCaller(iterationsGET, { params })).json();
		expect(body.runId).toBe('run1');
		expect(body.iterations.map((i: { key: string }) => i.key)).toEqual([
			'team-a/suite/run1/s0-i1.json',
			'team-a/suite/run1/s0-i2.json',
			'team-a/suite/run1/s1-i1.json'
		]);
		expect(body.iterations[0]).toMatchObject({ scenario: 'first', status: 'Passed', assertionsTotal: 2, durationMs: 5 });
		expect(body.iterations[1]).toMatchObject({ status: 'Failed' });
	});

	it("answers with the door's refusal when it refuses, not a half list", async () => {
		mocks.fetch.mockResolvedValue(json({ error: 'no' }, 403));
		expect((await asCaller(iterationsGET, { params })).status).toBe(403);
	});

	it('reads one transcript by key within the suite, and refuses a key outside it', async () => {
		mocks.fetch.mockResolvedValue(json({ assertions: [] }));
		const ok = await asCaller(transcriptGET, { params, url: urlOf('/x?key=team-a/suite/run1/s0-i1.json') });
		expect(await ok.json()).toEqual({ assertions: [] });
		for (const key of ['', 'team-a/other/run1/s0-i1.json', 'team-a/suite/../x']) {
			mocks.fetch.mockClear();
			const bad = await asCaller(transcriptGET, { params, url: urlOf(`/x?key=${key}`) });
			expect(bad.status).toBe(400);
			expect(mocks.fetch).not.toHaveBeenCalled();
		}
	});

	it('is a 404 for a transcript the door says is absent, and for a suite that names no crew', async () => {
		mocks.fetch.mockResolvedValue(json({}, 404));
		expect((await asCaller(transcriptGET, { params, url: urlOf('/x?key=team-a/suite/run1/s0-i1.json') })).status).toBe(404);
		mocks.getCrewFitnessSuite.mockResolvedValue({ spec: { iterations: 1, scripts: [] } });
		expect((await asCaller(scoresGET, { params })).status).toBe(404);
	});
});
