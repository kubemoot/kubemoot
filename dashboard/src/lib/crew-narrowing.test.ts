import { describe, expect, it } from 'vitest';
import { inMoot, narrowToCrew, ownerCrews, type OwnedObject } from './crew-narrowing.js';

const obj = (name: string, extra: Partial<OwnedObject> = {}, namespace = 'moot-a'): OwnedObject => ({ metadata: { name, namespace }, ...extra });

describe('ownerCrews', () => {
	it.each([
		['agents', obj('a1', { metadata: { name: 'a1', labels: { 'kubemoot.ai/crew': 'alpha' } } }), ['alpha']],
		['crews', obj('alpha'), ['alpha']],
		['recruitments', obj('r1', { spec: { crew: 'alpha' } }), ['alpha']],
		['crewfitnesses', obj('t1', { spec: { crewRef: 'beta' } }), ['beta']],
		['crewfitnesssuites', obj('s1', { spec: { crewRef: 'beta' } }), ['beta']],
		['skills', obj('k1', { spec: {} }), []],
		['mcpservers', obj('m1'), []]
	])('%s %#', (plural, o, expected) => {
		expect(ownerCrews(plural, o)).toEqual(expected);
	});

	it('reads a prompt module of the crew and agent layers from the crew and agent that list it', () => {
		const crews = [obj('alpha', { spec: { promptRefs: ['style'] } }), obj('beta', { spec: { promptRefs: ['other'] } })];
		const agents = [obj('ag', { metadata: { name: 'ag', namespace: 'moot-a', labels: { 'kubemoot.ai/crew': 'beta' } }, spec: { prompt: { promptRefs: ['style'] } } })];
		const module = obj('style', { metadata: { name: 'style', namespace: 'moot-a', labels: { 'kubemoot.ai/layer': 'crew' } } });
		expect(ownerCrews('promptmodules', module, { crews, agents }).sort((a, b) => a.localeCompare(b))).toEqual(['alpha', 'beta']);
		const elsewhere = { ...module, metadata: { ...module.metadata, namespace: 'moot-b' } };
		expect(ownerCrews('promptmodules', elsewhere, { crews, agents })).toEqual([]);
	});

	it('reads a scheduling policy from the crews of its namespace that name it, however many', () => {
		const crews = [
			obj('alpha', { spec: { schedulingPolicyRef: 'shared' } }),
			obj('beta', { spec: { schedulingPolicyRef: 'shared' } }),
			obj('gamma', { spec: { schedulingPolicyRef: 'own' } }),
			obj('other-moot', { spec: { schedulingPolicyRef: 'shared' } }, 'moot-b')
		];
		const policy = obj('shared');
		expect(ownerCrews('crewschedulingpolicies', policy, { crews, agents: [] })).toEqual(['alpha', 'beta']);
		expect(ownerCrews('crewschedulingpolicies', obj('unused'), { crews, agents: [] })).toEqual([]);
	});

	it('treats a policy no crew names as shared, and one a crew names as that crew\'s', () => {
		const crews = [obj('alpha', { spec: { schedulingPolicyRef: 'p1' } })];
		const ctx = { crews, agents: [] };
		expect(narrowToCrew('crewschedulingpolicies', [obj('p1'), obj('p2')], 'alpha', ctx).map((n) => [n.item.metadata.name, n.shared])).toEqual([
			['p1', false],
			['p2', true]
		]);
		expect(narrowToCrew('crewschedulingpolicies', [obj('p1'), obj('p2')], 'beta', ctx).map((n) => n.item.metadata.name)).toEqual(['p2']);
	});

	it('treats base, archetype and Moot layer modules as shared', () => {
		const crews = [obj('alpha', { spec: { promptRefs: ['base-rules'] } })];
		for (const layer of ['base', 'moot-archetype', 'moot', 'crew-archetype']) {
			const module = obj('base-rules', { metadata: { name: 'base-rules', namespace: 'moot-a', labels: { 'kubemoot.ai/layer': layer } } });
			expect(ownerCrews('promptmodules', module, { crews, agents: [] })).toEqual([]);
		}
	});
});

describe('narrowToCrew', () => {
	const mine = obj('t1', { spec: { crewRef: 'alpha' } });
	const theirs = obj('t2', { spec: { crewRef: 'beta' } });
	const shared = obj('t3', { spec: {} });

	it("keeps the chosen crew's objects and the shared ones, marked", () => {
		const shown = narrowToCrew('crewfitnesses', [mine, theirs, shared], 'alpha');
		expect(shown.map((n) => [n.item.metadata.name, n.shared])).toEqual([
			['t1', false],
			['t3', true]
		]);
	});

	it('lists everything, unmarked, when no crew is chosen', () => {
		const shown = narrowToCrew('crewfitnesses', [mine, theirs, shared], '');
		expect(shown).toHaveLength(3);
		expect(shown.every((n) => !n.shared)).toBe(true);
	});

	it('narrows crews by name and agents by label', () => {
		expect(narrowToCrew('crews', [obj('alpha'), obj('beta')], 'beta').map((n) => n.item.metadata.name)).toEqual(['beta']);
		const agent = obj('a', { metadata: { name: 'a', labels: { 'kubemoot.ai/crew': 'alpha' } } });
		expect(narrowToCrew('agents', [agent], 'beta')).toEqual([]);
	});

	it('shows every skill under any crew, marked shared', () => {
		const shown = narrowToCrew('skills', [obj('s')], 'alpha');
		expect(shown).toEqual([{ item: obj('s'), shared: true }]);
	});
});

describe('inMoot', () => {
	const grant = obj('g', { spec: { namespace: 'moot-a' } });
	it('narrows a bus access to the Moot it serves', () => {
		expect(inMoot('busaccesses', grant, 'moot-a')).toBe(true);
		expect(inMoot('busaccesses', grant, 'moot-b')).toBe(false);
		expect(inMoot('busaccesses', grant, '')).toBe(true);
	});
	it('leaves other kinds alone', () => {
		expect(inMoot('mcpservers', obj('m'), 'moot-b')).toBe(true);
	});
});
