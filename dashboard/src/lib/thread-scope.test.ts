import { describe, expect, it } from 'vitest';
import { belongsTo, scopeKeyOf, scopeSwitches } from './thread-scope';

const pilot = { namespace: 'pilot', crew: 'homelab-pilot' };
const shell = { namespace: 'shell', crew: 'homelab-shell' };

describe('belongsTo', () => {
	it('keeps the threads of two Moots apart', () => {
		expect(belongsTo(pilot, pilot)).toBe(true);
		expect(belongsTo(pilot, shell)).toBe(false);
		expect(belongsTo(shell, pilot)).toBe(false);
	});

	it('matches namespace and crew exactly, never by a part of a name', () => {
		expect(belongsTo({ namespace: 'pilot', crew: 'cluster-shell' }, shell)).toBe(false);
		expect(belongsTo({ namespace: 'shell', crew: 'shell' }, shell)).toBe(false);
		expect(belongsTo({ namespace: 'pilot', crew: 'homelab-shell' }, shell)).toBe(false);
	});

	it('gives a thread of unknown scope to no crew', () => {
		expect(belongsTo({}, shell)).toBe(false);
		expect(belongsTo({ namespace: 'shell' }, shell)).toBe(false);
		expect(belongsTo({ crew: 'homelab-shell' }, shell)).toBe(false);
	});
});

describe('scopeKeyOf', () => {
	it('names the scope, and nothing when none is chosen', () => {
		expect(scopeKeyOf(pilot)).toBe('pilot/homelab-pilot');
		expect(scopeKeyOf(null)).toBe('');
	});
});

describe('scopeSwitches', () => {
	it('reports a change from one chosen crew to another, not the first choice or the same one again', () => {
		const switched = scopeSwitches();
		expect(switched(null)).toBe(false);
		expect(switched(pilot)).toBe(false);
		expect(switched({ ...pilot })).toBe(false);
		expect(switched(shell)).toBe(true);
		expect(switched(null)).toBe(false);
		expect(switched(shell)).toBe(false);
		expect(switched(pilot)).toBe(true);
	});
});
