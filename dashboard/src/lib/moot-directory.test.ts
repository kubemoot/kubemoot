import { describe, expect, it } from 'vitest';
import { conditionViews, crewsOfMoot, mootOptionLabel } from './moot-directory.js';

describe('the Moot list', () => {
	it('names a Moot by its namespace alone when it is named for it, and an entry carries no noMoot', () => {
		const entry = { name: 'team-a', namespace: 'team-a', canListAll: false };
		expect(mootOptionLabel(entry)).toBe('team-a');
		expect(Object.keys(entry)).not.toContain('noMoot');
	});

	it('names a Moot by its name and its namespace when the pattern made them differ', () => {
		expect(mootOptionLabel({ name: 'pilot', namespace: 'moot-pilot', canListAll: false })).toBe('pilot (moot-pilot)');
	});

	it('narrows the crews to one Moot', () => {
		const crews = [
			{ namespace: 'a', crew: 'x', displayName: 'X' },
			{ namespace: 'b', crew: 'y', displayName: 'Y' }
		];
		expect(crewsOfMoot(crews, 'a').map((c) => c.crew)).toEqual(['x']);
		expect(crewsOfMoot(crews, 'none')).toEqual([]);
	});
});

describe('conditionViews', () => {
	it('lists Ready, Authentication, Bus and Store in that order, with the bus message', () => {
		const views = conditionViews([
			{ type: 'Bus', status: 'False', reason: 'x', message: 'account not signed', lastTransitionTime: '' },
			{ type: 'Ready', status: 'True', reason: 'x', message: '', lastTransitionTime: '' }
		]);
		expect(views.map((v) => v.type)).toEqual(['Ready', 'Authentication', 'Bus', 'Store']);
		expect(views[2]).toEqual({ type: 'Bus', status: 'False', message: 'account not signed' });
		expect(views[1].status).toBe('Unknown');
	});

	it('is all Unknown when the Moot has recorded nothing', () => {
		expect(conditionViews(undefined).every((v) => v.status === 'Unknown' && v.message === '')).toBe(true);
	});
});
