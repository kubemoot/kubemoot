import { describe, expect, it, vi } from 'vitest';

const listNamespace = vi.fn();

vi.mock('./client.js', () => ({ getCoreApi: () => ({ listNamespace }), getServiceAccountCoreApi: () => ({ listNamespace }) }));

const { crewEntries, withAccelerator } = await import('./nodes');

function crewCr(namespace: string | undefined, name: string | undefined, displayName?: string) {
	return {
		metadata: {
			name,
			namespace,
			annotations: displayName === undefined ? undefined : { 'kubemoot.ai/display-name': displayName }
		}
	};
}

describe('withAccelerator', () => {
	it('sends the accelerator summary under accelerator and the deprecated gpu', () => {
		const node = { metadata: { name: 'n1' }, status: { capacity: { 'nvidia.com/gpu': '2' } } };
		const out = withAccelerator(node as never);
		expect(out.accelerator).toMatchObject({ present: true, count: 2 });
		expect(out.gpu).toEqual(out.accelerator);
		expect(out.metadata.name).toBe('n1');
	});

	it('reports no accelerator on both names for a node without one', () => {
		const out = withAccelerator({ metadata: { name: 'cpu-only' }, status: { capacity: { cpu: '8' } } } as never);
		expect(out.accelerator).toEqual({ present: false });
		expect(out.gpu).toEqual({ present: false });
	});
});

describe('crewEntries', () => {
	it('lists each Crew resource with its display name, or its technical name when it has none', () => {
		expect(
			crewEntries([crewCr('guide', 'homelab-health-guide', 'Homelab Health Guide'), crewCr('pilot', 'homelab-pilot'), crewCr('blank', 'x', '   ')])
		).toEqual([
			{ namespace: 'guide', crew: 'homelab-health-guide', displayName: 'Homelab Health Guide' },
			{ namespace: 'pilot', crew: 'homelab-pilot', displayName: 'homelab-pilot' },
			{ namespace: 'blank', crew: 'x', displayName: 'x' }
		]);
	});

	it('drops a Crew with no name or namespace, and one with no metadata', () => {
		expect(crewEntries([{}, { metadata: null }, crewCr(undefined, 'a'), crewCr('ns', undefined), crewCr('pilot', 'homelab-pilot')])).toEqual([
			{ namespace: 'pilot', crew: 'homelab-pilot', displayName: 'homelab-pilot' }
		]);
	});

	it('sorts by display name, then technical name, then namespace, by code unit', () => {
		const entries = crewEntries([crewCr('b', 'zeta'), crewCr('a', 'zeta'), crewCr('c', 'alpha', 'Zulu'), crewCr('d', 'mid', 'Alpha Team')]);
		expect(entries.map((e) => `${e.namespace}/${e.crew}`)).toEqual(['d/mid', 'c/alpha', 'a/zeta', 'b/zeta']);
	});

	it('is empty for empty input', () => {
		expect(crewEntries([])).toEqual([]);
	});
});
