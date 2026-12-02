import { describe, expect, it } from 'vitest';
import { factsOf, toFact } from './crew-memory-facts';

const fact = { topic: 'ports', key: 'api', value: '8080', learnedBy: 'scout', learnedAt: '2026-12-01T00:00:00Z', usedAt: '2026-12-02T00:00:00Z' };

describe('toFact', () => {
	it('keeps the fields the page shows and adds the scope', () => {
		expect(toFact('ns', 'pilot', fact)).toEqual({ namespace: 'ns', crew: 'pilot', scope: 'crew', ...fact });
	});

	it("reads the scope: the Moot's fact names no crew, an unknown scope is the crew's", () => {
		expect(toFact('ns', 'pilot', { ...fact, scope: 'moot' })).toMatchObject({ scope: 'moot', crew: '' });
		expect(toFact('ns', 'pilot', { ...fact, scope: 'person' })).toMatchObject({ scope: 'person', crew: 'pilot' });
		expect(toFact('ns', 'pilot', { ...fact, scope: 'other' })).toMatchObject({ scope: 'crew' });
	});

	it('uses learnedAt when the fact was never used', () => {
		expect(toFact('ns', 'pilot', { ...fact, usedAt: undefined })?.usedAt).toBe(fact.learnedAt);
	});

	it('turns a field that is not text into an empty one', () => {
		expect(toFact('ns', 'pilot', { ...fact, value: 7, learnedBy: null })).toMatchObject({ value: '', learnedBy: '' });
	});

	it.each([null, 'text', 3, [], {}, { topic: 'a' }, { key: 'b' }, { topic: 1, key: 2 }])('leaves out %j', (raw) => {
		expect(toFact('ns', 'pilot', raw)).toBeNull();
	});
});

describe('factsOf', () => {
	it('reads { facts } and a bare list alike, skipping entries that are not facts', () => {
		expect(factsOf('ns', 'pilot', { facts: [fact, 'junk'] })).toHaveLength(1);
		expect(factsOf('ns', 'pilot', [fact, fact])).toHaveLength(2);
	});

	it.each([null, undefined, 'x', 5, {}, { facts: 'no' }])('gives none for %j', (body) => {
		expect(factsOf('ns', 'pilot', body)).toEqual([]);
	});
});
