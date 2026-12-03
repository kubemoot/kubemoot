// @vitest-environment node
import { beforeEach, describe, expect, it, vi } from 'vitest';

interface Fake {
	signedIn: boolean;
	readable: Set<string>;
	crews: Record<string, unknown[] | Error>;
	allCrews: unknown[];
	moots: unknown[] | Error;
	listAll: Set<string>;
	acrossAll: boolean;
	catalogKinds: Set<string>;
	listKindCalls: string[];
	listCrewsCalls: string[];
}
const mocks = vi.hoisted((): Fake => ({ signedIn: true, readable: new Set(), crews: {}, allCrews: [], moots: [], listAll: new Set(), acrossAll: false, catalogKinds: new Set(), listKindCalls: [], listCrewsCalls: [] }));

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
	listMoots: async () => {
		if (mocks.moots instanceof Error) throw mocks.moots;
		return mocks.moots;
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

const WITH_MOOT = { type: 'Moot', status: 'True', reason: 'Served' };
const crew = (namespace: string, name: string, condition?: object) => ({ metadata: { namespace, name }, status: { conditions: condition ? [condition] : [] } });
const moot = (name: string, namespace: string, status: object = {}) => ({ metadata: { name }, status: { namespace, ...status } });
const failure = (code: number) => Object.assign(new Error(`HTTP ${code}`), { code });

beforeEach(() => {
	mocks.signedIn = true;
	mocks.readable = new Set();
	mocks.crews = {};
	mocks.allCrews = [];
	mocks.moots = [];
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
		expect(dir.moots).toEqual([{ name: 'team-guide', namespace: 'team-guide', canListAll: false }]);
		expect(mocks.listCrewsCalls).toEqual(['team-guide']);
	});

	it('lists each namespace with its own entry, which carries no noMoot', async () => {
		mocks.readable = new Set(['a', 'b']);
		mocks.crews = { a: [crew('a', 'x')], b: [crew('b', 'y', WITH_MOOT)] };
		const dir = await readableDirectory();
		expect(dir.moots.map((m) => Object.keys(m).toSorted((a, b) => a.localeCompare(b)))).toEqual([['canListAll', 'name', 'namespace'], ['canListAll', 'name', 'namespace']]);
	});

	it('names each entry for the Moot that owns its namespace, which may be named otherwise', async () => {
		mocks.readable = new Set(['moot-pilot', 'plain']);
		mocks.crews = { 'moot-pilot': [crew('moot-pilot', 'guide')], plain: [crew('plain', 'x')] };
		mocks.moots = [moot('pilot', 'moot-pilot')];
		const dir = await readableDirectory();
		expect(dir.moots.map((m) => [m.name, m.namespace])).toEqual([['pilot', 'moot-pilot'], ['plain', 'plain']]);
	});

	it('still lists the namespaces when the Moot list cannot be read', async () => {
		mocks.readable = new Set(['a']);
		mocks.crews = { a: [crew('a', 'x')] };
		mocks.moots = failure(500);
		expect((await readableDirectory()).moots.map((m) => m.name)).toEqual(['a']);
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
		expect(dir.moots).toEqual([{ name: 'team-a', namespace: 'team-a', canListAll: false }]);
	});
});

describe('readableMoots', () => {
	it('reads each Moot with its door address, crews and conditions', async () => {
		mocks.readable = new Set(['a']);
		mocks.crews = { a: [crew('a', 'x', WITH_MOOT)] };
		mocks.moots = [
			moot('alpha', 'a', { doorAddress: 'https://moot-door.a.svc', crews: [{ name: 'x' }, { name: 'w' }], conditions: [{ type: 'Ready', status: 'True', message: 'ok' }, { type: 'Bus', status: 'False', message: 'account not signed' }] })
		];
		const [row] = await readableMoots();
		expect(row).toMatchObject({ name: 'alpha', namespace: 'a', state: 'found', doorAddress: 'https://moot-door.a.svc', crews: ['w', 'x'] });
		expect(row.conditions).toEqual([
			{ type: 'Ready', status: 'True', message: 'ok' },
			{ type: 'Authentication', status: 'Unknown', message: '' },
			{ type: 'Bus', status: 'False', message: 'account not signed' },
			{ type: 'Store', status: 'Unknown', message: '' }
		]);
	});

	it('shows a namespace whose Moot the list does not show as an error row, never as a missing one', async () => {
		mocks.readable = new Set(['has', 'gone']);
		mocks.crews = { has: [crew('has', 'a')], gone: [crew('gone', 'c')] };
		mocks.moots = [moot('has', 'has')];
		const rows = await readableMoots();
		expect(rows.map((r) => [r.namespace, r.state])).toEqual([['gone', 'error'], ['has', 'found']]);
	});

	it('shows every namespace as denied when the Moot list is refused, and as an error when it fails', async () => {
		mocks.readable = new Set(['a', 'b']);
		mocks.crews = { a: [crew('a', 'x')], b: [crew('b', 'y')] };
		mocks.moots = failure(403);
		expect((await readableMoots()).map((r) => r.state)).toEqual(['denied', 'denied']);
		mocks.moots = failure(500);
		expect((await readableMoots()).map((r) => r.state)).toEqual(['error', 'error']);
	});

	it('lists only the Moots the operator returned: one the person may not see is not a row of its own', async () => {
		mocks.readable = new Set(['mine']);
		mocks.crews = { mine: [crew('mine', 'x')] };
		mocks.moots = [moot('mine', 'mine')];
		expect((await readableMoots()).map((r) => r.name)).toEqual(['mine']);
	});

	it('still shows a Moot being deleted, which holds until its crews are gone', async () => {
		mocks.readable = new Set(['a']);
		mocks.crews = { a: [crew('a', 'x')] };
		mocks.moots = [{ metadata: { name: 'a', deletionTimestamp: '2026-12-02T00:00:00Z' }, status: { namespace: 'a', doorAddress: 'x' } }];
		expect((await readableMoots())[0].state).toBe('found');
	});
});
