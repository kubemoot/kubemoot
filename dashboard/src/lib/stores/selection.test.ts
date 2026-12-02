import { get } from 'svelte/store';
import { beforeEach, describe, expect, it } from 'vitest';
import { crewDirectory } from './crews';
import { namespace } from './namespace';
import { crew, selectedScope } from './selection';

const dir = [
	{ namespace: 'a', crew: 'alpha', displayName: 'Alpha' },
	{ namespace: 'a', crew: 'beta', displayName: 'Beta' }
];

beforeEach(() => {
	crewDirectory.set(dir);
	namespace.set('');
	crew.set('');
});

describe('selectedScope', () => {
	it('is null with no Moot chosen', () => {
		expect(get(selectedScope)).toBeNull();
	});

	it('is the chosen crew of the chosen Moot', () => {
		namespace.set('a');
		crew.set('beta');
		expect(get(selectedScope)).toEqual({ namespace: 'a', crew: 'beta' });
	});

	it("falls back to the Moot's first crew when none is chosen or the chosen one is not in it", () => {
		namespace.set('a');
		expect(get(selectedScope)).toEqual({ namespace: 'a', crew: 'alpha' });
		crew.set('elsewhere');
		expect(get(selectedScope)).toEqual({ namespace: 'a', crew: 'alpha' });
	});

	it('is null for a Moot with no crew in the directory', () => {
		namespace.set('empty');
		expect(get(selectedScope)).toBeNull();
	});
});

describe('the crew store', () => {
	it('remembers the choice in the browser', () => {
		crew.set('beta');
		expect(localStorage.getItem('kubemoot-dashboard-crew')).toBe('beta');
	});
});
