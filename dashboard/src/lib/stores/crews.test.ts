import { get } from 'svelte/store';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { CrewEntry } from '#lib/crew-display-name.js';
import { crewDirectory, loadCrewDirectory, mootDirectory } from './crews';
import { canListAcrossNamespaces, catalogAccess } from './resource-namespace';

const pilot: CrewEntry = { namespace: 'pilot', crew: 'homelab-pilot', displayName: 'Homelab Pilot' };

function respond(body: unknown): typeof fetch {
	return vi.fn(async () => ({ json: async () => body }) as unknown as Response);
}

describe('crewDirectory', () => {
	beforeEach(() => crewDirectory.set([]));

	it('starts empty and holds what is set', () => {
		expect(get(crewDirectory)).toEqual([]);
		crewDirectory.set([pilot]);
		expect(get(crewDirectory)).toEqual([pilot]);
	});
});

describe('loadCrewDirectory', () => {
	beforeEach(() => crewDirectory.set([pilot]));

	it('fills the directory from the endpoint', async () => {
		const fetchFn = respond({ crews: [pilot] });
		crewDirectory.set([]);
		await loadCrewDirectory(fetchFn, '/dashboard/api/namespaces');
		expect(fetchFn).toHaveBeenCalledWith('/dashboard/api/namespaces');
		expect(get(crewDirectory)).toEqual([pilot]);
	});

	it('empties the directory for an error body or an unexpected shape', async () => {
		await loadCrewDirectory(respond({ error: 'Failed to list crews' }), '/api/namespaces');
		expect(get(crewDirectory)).toEqual([]);

		crewDirectory.set([pilot]);
		await loadCrewDirectory(respond({ crews: 'not a list' }), '/api/namespaces');
		expect(get(crewDirectory)).toEqual([]);

		crewDirectory.set([pilot]);
		await loadCrewDirectory(respond(null), '/api/namespaces');
		expect(get(crewDirectory)).toEqual([]);
	});

	it('empties the directory when the request or the body fails', async () => {
		await loadCrewDirectory(vi.fn(async () => Promise.reject(new Error('offline'))), '/api/namespaces');
		expect(get(crewDirectory)).toEqual([]);

		crewDirectory.set([pilot]);
		const badJson = vi.fn(async () => ({ json: async () => Promise.reject(new SyntaxError('bad json')) }) as unknown as Response);
		await loadCrewDirectory(badJson, '/api/namespaces');
		expect(get(crewDirectory)).toEqual([]);
	});
});

describe('loadCrewDirectory and the Moots', () => {
	const moot = { name: 'pilot', namespace: 'pilot', canListAll: false };

	it('fills the Moots beside the crews, and empties them with the crews on a failure', async () => {
		await loadCrewDirectory(respond({ crews: [pilot], moots: [moot] }), '/x');
		expect(get(mootDirectory)).toEqual([moot]);
		await loadCrewDirectory(vi.fn(async () => Promise.reject(new Error('offline'))), '/x');
		expect(get(mootDirectory)).toEqual([]);
		expect(get(crewDirectory)).toEqual([]);
	});

	it('takes an answer with no Moots as having none', async () => {
		mootDirectory.set([moot]);
		await loadCrewDirectory(respond({ crews: [pilot] }), '/x');
		expect(get(mootDirectory)).toEqual([]);
	});
});

describe('loadCrewDirectory, late answers', () => {
	it('drops an answer once it is no longer the current one', async () => {
		crewDirectory.set([]);
		await loadCrewDirectory(respond({ crews: [pilot] }), '/x', () => false);
		expect(get(crewDirectory)).toEqual([]);
	});
});

describe('canListAcrossNamespaces', () => {
	it('follows the endpoint and is false for a failure or a missing field', async () => {
		await loadCrewDirectory(respond({ crews: [], moots: [], listsAcrossNamespaces: true }), '/api/namespaces');
		expect(get(canListAcrossNamespaces)).toBe(true);
		await loadCrewDirectory(respond({ crews: [], moots: [] }), '/api/namespaces');
		expect(get(canListAcrossNamespaces)).toBe(false);
		await loadCrewDirectory(respond({ listsAcrossNamespaces: true }), '/api/namespaces');
		expect(get(canListAcrossNamespaces)).toBe(true);
		await loadCrewDirectory(vi.fn(async () => Promise.reject(new Error('down'))), '/api/namespaces');
		expect(get(canListAcrossNamespaces)).toBe(false);
	});
});

describe('catalogAccess', () => {
	it('follows the endpoint and is no access for a failure, a missing field or a malformed one', async () => {
		await loadCrewDirectory(respond({ catalog: { namespace: 'kubemoot', kinds: ['models', 7, 'mcpcatalogs'] } }), '/api/namespaces');
		expect(get(catalogAccess)).toEqual({ namespace: 'kubemoot', kinds: ['models', 'mcpcatalogs'] });
		await loadCrewDirectory(respond({ crews: [] }), '/api/namespaces');
		expect(get(catalogAccess)).toEqual({ namespace: '', kinds: [] });
		await loadCrewDirectory(respond({ catalog: { namespace: 5, kinds: 'models' } }), '/api/namespaces');
		expect(get(catalogAccess)).toEqual({ namespace: '', kinds: [] });
		await loadCrewDirectory(vi.fn(async () => Promise.reject(new Error('down'))), '/api/namespaces');
		expect(get(catalogAccess)).toEqual({ namespace: '', kinds: [] });
	});
});
