// @vitest-environment node
import { beforeEach, describe, expect, it, vi } from 'vitest';

interface Fake {
	signedIn: boolean;
	readable: Set<string>;
	crews: Record<string, unknown[] | Error>;
	allCrews: unknown[];
	moots: Record<string, unknown>;
	listAll: Set<string>;
	acrossAll: boolean;
	catalogKinds: Set<string>;
	listKindCalls: string[];
	listCrewsCalls: string[];
}
const mocks = vi.hoisted((): Fake => ({ signedIn: true, readable: new Set(), crews: {}, allCrews: [], moots: {}, listAll: new Set(), acrossAll: false, catalogKinds: new Set(), listKindCalls: [], listCrewsCalls: [] }));

vi.mock('../auth/identity.js', () => ({ callerToken: () => (mocks.signedIn ? {} : undefined) }));
vi.mock('../scope.js', () => ({
	callerNamespaces: async () => (mocks.signedIn ? mocks.readable : null),
	scopeItems: async (items: unknown[]) => items
}));
vi.mock('./crew-access.js', () => ({ mayListConversations: async (ns: string) => mocks.listAll.has(ns), mayListAcrossNamespaces: async () => mocks.acrossAll,
	mayListKind: async (ns: string, plural: string) => {
		mocks.listKindCalls.push(`${ns}/${plural}`);
		return mocks.catalogKinds.has(plural);
	}
}));
vi.mock('../mode.js', () => ({ infraNamespace: () => 'kubemoot' }));
vi.mock('./kubemoot-crds.js', () => ({
	getMoot: async (namespace: string) => {
		const found = mocks.moots[namespace];
		if (found instanceof Error) throw found;
		return found;
	},
	listCrews: async (ns: string) => {
		mocks.listCrewsCalls.push(ns);
		if (ns === '') return { items: mocks.allCrews };
		const found = mocks.crews[ns];
		if (found instanceof Error) throw found;
		return { items: found ?? [] };
	}
}));

import { readableDirectory, readableMoots } from './readable';

const NO_MOOT = { type: 'Moot', status: 'False', reason: 'Defaulted' };
const WITH_MOOT = { type: 'Moot', status: 'True', reason: 'Served' };
const crew = (namespace: string, name: string, condition?: object) => ({ metadata: { namespace, name }, status: { conditions: condition ? [condition] : [] } });
const failure = (code: number) => Object.assign(new Error(`HTTP ${code}`), { code });

beforeEach(() => {
	mocks.signedIn = true;
	mocks.readable = new Set();
	mocks.crews = {};
	mocks.allCrews = [];
	mocks.moots = {};
	mocks.listAll = new Set();
	mocks.acrossAll = false;
	mocks.catalogKinds = new Set();
	mocks.listKindCalls = [];
	mocks.listCrewsCalls = [];
});

describe('readableDirectory', () => {
	it('lists a one-namespace person their namespace and its crews, asking for no cluster-wide list', async () => {
		mocks.readable = new Set(['team-guide']);
		mocks.crews = { 'team-guide': [crew('team-guide', 'guide', WITH_MOOT)] };
		const dir = await readableDirectory();
		expect(dir.crews).toEqual([{ namespace: 'team-guide', crew: 'guide', displayName: 'guide' }]);
		expect(dir.moots).toEqual([{ namespace: 'team-guide', noMoot: false, canListAll: false }]);
		expect(mocks.listCrewsCalls).toEqual(['team-guide']);
	});

	it('marks a namespace whose crews all run on defaults as having no Moot', async () => {
		mocks.readable = new Set(['plain', 'moot-ns']);
		mocks.crews = { plain: [crew('plain', 'a', NO_MOOT)], 'moot-ns': [crew('moot-ns', 'b', WITH_MOOT)] };
		const dir = await readableDirectory();
		expect(dir.moots.map((m) => [m.namespace, m.noMoot])).toEqual([['moot-ns', false], ['plain', true]]);
	});

	it('leaves out a readable namespace with no crew and one whose list fails', async () => {
		mocks.readable = new Set(['empty', 'broken', 'ok']);
		mocks.crews = { empty: [], broken: failure(500), ok: [crew('ok', 'c')] };
		const dir = await readableDirectory();
		expect(dir.moots.map((m) => m.namespace)).toEqual(['ok']);
	});

	it('says the person may list every caller only where the right is held', async () => {
		mocks.readable = new Set(['a', 'b']);
		mocks.crews = { a: [crew('a', 'x')], b: [crew('b', 'y')] };
		mocks.listAll = new Set(['b']);
		const dir = await readableDirectory();
		expect(dir.moots.map((m) => [m.namespace, m.canListAll])).toEqual([['a', false], ['b', true]]);
	});

	it('says whether the person may list across namespaces, and an anonymous viewer may', async () => {
		expect((await readableDirectory()).listsAcrossNamespaces).toBe(false);
		mocks.acrossAll = true;
		expect((await readableDirectory()).listsAcrossNamespaces).toBe(true);
		mocks.acrossAll = false;
		mocks.signedIn = false;
		expect((await readableDirectory()).listsAcrossNamespaces).toBe(true);
	});

	it('names the operator namespace and the catalog kinds the person may list there, one review per kind', async () => {
		mocks.catalogKinds = new Set(['models', 'modelservers']);
		const { catalog } = await readableDirectory();
		expect(catalog).toEqual({ namespace: 'kubemoot', kinds: ['models', 'modelservers'] });
		expect(mocks.listKindCalls.toSorted((a, b) => a.localeCompare(b))).toEqual(['kubemoot/embeddingmodels', 'kubemoot/mcpcatalogs', 'kubemoot/models', 'kubemoot/modelservers']);
	});

	it('offers an anonymous viewer every catalog kind without a review', async () => {
		mocks.signedIn = false;
		const { catalog } = await readableDirectory();
		expect(catalog.kinds).toEqual(['models', 'modelservers', 'embeddingmodels', 'mcpcatalogs']);
		expect(mocks.listKindCalls).toEqual([]);
	});

	it('is empty for a person who may read no namespace', async () => {
		expect(await readableDirectory()).toEqual({ crews: [], moots: [], listsAcrossNamespaces: false, catalog: { namespace: 'kubemoot', kinds: [] } });
	});

	it('reads an anonymous viewer from the instance list and offers no cross-person view', async () => {
		mocks.signedIn = false;
		mocks.allCrews = [crew('team-a', 'c1', WITH_MOOT)];
		mocks.crews = { 'team-a': [crew('team-a', 'c1', WITH_MOOT)] };
		mocks.listAll = new Set(['team-a']);
		const dir = await readableDirectory();
		expect(dir.moots).toEqual([{ namespace: 'team-a', noMoot: false, canListAll: false }]);
	});
});

describe('readableMoots', () => {
	it('reads each Moot with its door address, crews and conditions', async () => {
		mocks.readable = new Set(['a']);
		mocks.crews = { a: [crew('a', 'x', WITH_MOOT)] };
		mocks.moots = {
			a: { status: { doorAddress: 'https://moot-door.a.svc', crews: [{ name: 'x' }, { name: 'w' }], conditions: [{ type: 'Ready', status: 'True', message: 'ok' }, { type: 'Bus', status: 'False', message: 'account not signed' }] } }
		};
		const [row] = await readableMoots();
		expect(row).toMatchObject({ namespace: 'a', state: 'found', doorAddress: 'https://moot-door.a.svc', crews: ['w', 'x'] });
		expect(row.conditions).toEqual([
			{ type: 'Ready', status: 'True', message: 'ok' },
			{ type: 'Authentication', status: 'Unknown', message: '' },
			{ type: 'Bus', status: 'False', message: 'account not signed' },
			{ type: 'Store', status: 'Unknown', message: '' }
		]);
	});

	it('lists a namespace of defaults as none without asking for a Moot', async () => {
		mocks.readable = new Set(['plain']);
		mocks.crews = { plain: [crew('plain', 'a', NO_MOOT)] };
		mocks.moots = { plain: failure(500) };
		expect(await readableMoots()).toMatchObject([{ namespace: 'plain', state: 'none', crews: ['a'] }]);
	});

	it('shows a Moot the person may not read as denied, and any other failure as an error', async () => {
		mocks.readable = new Set(['denied', 'down', 'gone']);
		mocks.crews = { denied: [crew('denied', 'a')], down: [crew('down', 'b')], gone: [crew('gone', 'c')] };
		mocks.moots = { denied: failure(403), down: failure(500), gone: failure(404) };
		const rows = await readableMoots();
		expect(rows.map((r) => [r.namespace, r.state])).toEqual([['denied', 'denied'], ['down', 'error'], ['gone', 'none']]);
	});

	it('treats a Moot being deleted as none', async () => {
		mocks.readable = new Set(['a']);
		mocks.crews = { a: [crew('a', 'x')] };
		mocks.moots = { a: { metadata: { deletionTimestamp: '2026-12-02T00:00:00Z' }, status: { doorAddress: 'x' } } };
		expect((await readableMoots())[0].state).toBe('none');
	});
});
