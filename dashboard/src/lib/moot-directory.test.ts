import { describe, expect, it } from 'vitest';
import { conditionViews, crewsOfMoot, hasNoMoot, mootOptionLabel } from './moot-directory.js';

const defaulted = { type: 'Moot', status: 'False' as const, reason: 'Defaulted', message: '', lastTransitionTime: '' };
const served = { ...defaulted, status: 'True' as const, reason: 'Served' };

describe('hasNoMoot', () => {
	it('is true when every crew says it runs on defaults', () => {
		expect(hasNoMoot([{ status: { conditions: [defaulted] } }, { status: { conditions: [defaulted] } }])).toBe(true);
	});

	it('is false when a crew is served by a Moot, says nothing, or the namespace has no crew', () => {
		expect(hasNoMoot([{ status: { conditions: [defaulted] } }, { status: { conditions: [served] } }])).toBe(false);
		expect(hasNoMoot([{ status: { conditions: [] } }])).toBe(false);
		expect(hasNoMoot([{}])).toBe(false);
		expect(hasNoMoot([])).toBe(false);
	});
});

describe('the Moot list', () => {
	it('names a Moot by its namespace and marks a namespace that has none', () => {
		expect(mootOptionLabel({ namespace: 'team-a', noMoot: false, canListAll: false })).toBe('team-a');
		expect(mootOptionLabel({ namespace: 'plain', noMoot: true, canListAll: false })).toBe('plain (no Moot)');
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
