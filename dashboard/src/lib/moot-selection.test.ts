import { describe, expect, it } from 'vitest';
import type { CrewEntry } from '#lib/crew-display-name.js';
import type { MootEntry } from '#lib/moot-directory.js';
import { NO_SELECTION, resolveSelection, sameSelection, wantedSelection, withSelection } from './moot-selection.js';

const crews: CrewEntry[] = [
	{ namespace: 'a', crew: 'alpha', displayName: 'Alpha' },
	{ namespace: 'a', crew: 'beta', displayName: 'Beta' },
	{ namespace: 'b', crew: 'gamma', displayName: 'Gamma' }
];
const moots: MootEntry[] = [
	{ name: 'a', namespace: 'a', canListAll: false },
	{ name: 'b', namespace: 'b', canListAll: false }
];

describe('resolveSelection', () => {
	it('keeps a Moot and crew that exist', () => {
		expect(resolveSelection({ namespace: 'a', crew: 'beta' }, crews, moots)).toEqual({ namespace: 'a', crew: 'beta' });
	});

	it('takes the first crew of the Moot when the crew is gone or none was chosen', () => {
		expect(resolveSelection({ namespace: 'a', crew: 'removed' }, crews, moots)).toEqual({ namespace: 'a', crew: 'alpha' });
		expect(resolveSelection({ namespace: 'b', crew: '' }, crews, moots)).toEqual({ namespace: 'b', crew: 'gamma' });
	});

	it('never keeps a crew of another Moot: choosing a Moot narrows the crews to it', () => {
		expect(resolveSelection({ namespace: 'b', crew: 'alpha' }, crews, moots)).toEqual({ namespace: 'b', crew: 'gamma' });
	});

	it('takes the first Moot when the wanted one is not readable, and has no All', () => {
		expect(resolveSelection({ namespace: 'kube-system', crew: '' }, crews, moots)).toEqual({ namespace: 'a', crew: 'alpha' });
		expect(resolveSelection(NO_SELECTION, crews, moots)).toEqual({ namespace: 'a', crew: 'alpha' });
	});

	it('is no selection for a person who may read no Moot, and no crew for a Moot with none', () => {
		expect(resolveSelection({ namespace: 'a', crew: 'alpha' }, [], [])).toEqual(NO_SELECTION);
		expect(resolveSelection({ namespace: 'a', crew: '' }, [], moots)).toEqual({ namespace: 'a', crew: '' });
	});
});

describe('the choice in the address', () => {
	it('reads the address over what the browser remembered, and the remembered choice when the address has none', () => {
		const remembered = { namespace: 'b', crew: 'gamma' };
		expect(wantedSelection('?moot=a&crew=beta', remembered)).toEqual({ namespace: 'a', crew: 'beta' });
		expect(wantedSelection('?moot=a', remembered)).toEqual({ namespace: 'a', crew: '' });
		expect(wantedSelection('?q=gpu', remembered)).toEqual(remembered);
	});

	it('writes the choice into a copy of the query and keeps the other parameters', () => {
		expect(withSelection('?q=gpu&moot=old&crew=old', { namespace: 'a', crew: 'beta' }).toString()).toBe('q=gpu&moot=a&crew=beta');
		expect(withSelection('?moot=a&crew=x', NO_SELECTION).toString()).toBe('');
	});

	it('compares two choices', () => {
		expect(sameSelection({ namespace: 'a', crew: 'x' }, { namespace: 'a', crew: 'x' })).toBe(true);
		expect(sameSelection({ namespace: 'a', crew: 'x' }, { namespace: 'a', crew: 'y' })).toBe(false);
	});
});

describe('All, where a page offers it', () => {
	const both = { allMoots: true, allCrews: true };

	it('keeps All Moots and All crews when offered', () => {
		expect(resolveSelection({ namespace: '', crew: '' }, crews, moots, both)).toEqual({ namespace: '', crew: '' });
		expect(resolveSelection({ namespace: 'a', crew: '' }, crews, moots, both)).toEqual({ namespace: 'a', crew: '' });
	});

	it('chooses the first Moot and crew when All is not offered', () => {
		expect(resolveSelection({ namespace: '', crew: '' }, crews, moots)).toEqual({ namespace: 'a', crew: 'alpha' });
		expect(resolveSelection({ namespace: 'a', crew: '' }, crews, moots, { allMoots: true, allCrews: false })).toEqual({ namespace: 'a', crew: 'alpha' });
	});

	it('keeps a valid choice whether or not All is offered', () => {
		expect(resolveSelection({ namespace: 'a', crew: 'beta' }, crews, moots, both)).toEqual({ namespace: 'a', crew: 'beta' });
	});
});
