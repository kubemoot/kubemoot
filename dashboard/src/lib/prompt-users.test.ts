import { describe, expect, it } from 'vitest';
import { layerMembers, moduleUsers, promptRefsOf } from './prompt-users.js';
import type { LayerSource } from './prompt-layers.js';

const CREW_NS = 'pilot';

describe('layerMembers', () => {
	const sources = (module: string, layer: LayerSource['layer']): LayerSource[] => [{ file: 'a.md', layer, module, use: 'turn' }];
	const map = new Map<string, LayerSource[]>([
		['pilot/b', sources('m', 'crew')],
		['pilot/a', sources('m', 'crew')],
		['pilot/c', sources('m', 'agent')],
		['pilot/d', sources('other', 'crew')]
	]);

	it('lists the agents whose layers.json names the module in that layer, sorted', () => {
		expect(layerMembers('m', 'crew', map)).toEqual(['pilot/a', 'pilot/b']);
	});

	it('lists none for a module nobody uses', () => {
		expect(layerMembers('unused', 'crew', map)).toEqual([]);
	});
});

describe('moduleUsers', () => {
	const agent = (name: string, spec: unknown = {}, namespace = CREW_NS) => ({ metadata: { name, namespace }, spec });
	const layers = new Map<string, LayerSource[]>([
		[`${CREW_NS}/b`, [{ file: 'a.md', layer: 'crew', module: 'm', use: 'turn' }]],
		[`${CREW_NS}/c`, [{ file: 'a.md', layer: 'base', module: 'm', use: 'turn' }]]
	]);

	it('lists an agent by promptRefs, by layers, or both once with both reasons', () => {
		const users = moduleUsers('m', 'crew', [agent('a', { prompt: { promptRefs: ['m'] } }), agent('b'), agent('d', { promptRefs: ['m'] }), agent('e', { promptRefs: ['x'] })], layers);
		expect(users.map((u) => [u.name, u.via])).toEqual([
			['a', ['promptRefs']],
			['b', ['layers']],
			['d', ['promptRefs']]
		]);
		const both = moduleUsers('m', 'crew', [agent('b', { prompt: { promptRefs: ['m'] } })], layers);
		expect(both[0].via).toEqual(['promptRefs', 'layers']);
	});

	it('counts a layer member only in the layer the module is in', () => {
		expect(moduleUsers('m', 'base', [agent('b'), agent('c')], layers).map((u) => u.name)).toEqual(['c']);
	});

	it('lists nobody for a module nothing uses, and reads an agent with no spec', () => {
		expect(moduleUsers('zzz', 'crew', [agent('a', null)], layers)).toEqual([]);
		expect(promptRefsOf({ metadata: { name: 'x' } })).toEqual([]);
	});
});
