import { afterEach, describe, expect, it, vi } from 'vitest';
import { EVERYONE_KEY, askerLabel, clearEveryoneView, readEveryoneView, writeEveryoneView } from './everyone-view.js';

afterEach(() => {
	sessionStorage.clear();
	vi.restoreAllMocks();
});

describe('the kept Everyone\'s conversations view', () => {
	it('keeps the view for the person and reads it back', () => {
		writeEveryoneView('alice', { scope: 'team/guide', reason: 'checking a stuck run' });
		expect(readEveryoneView('alice')).toEqual({ scope: 'team/guide', reason: 'checking a stuck run' });
	});

	it('does not give one person the view another person opened', () => {
		writeEveryoneView('alice', { scope: 'team/guide', reason: 'why' });
		expect(readEveryoneView('bob')).toBeNull();
		expect(readEveryoneView(undefined)).toBeNull();
	});

	it('forgets the view on null, on no person and on clear', () => {
		writeEveryoneView('alice', { scope: 'team/guide', reason: 'why' });
		writeEveryoneView('alice', null);
		expect(sessionStorage.getItem(EVERYONE_KEY)).toBeNull();
		writeEveryoneView('alice', { scope: 'team/guide', reason: 'why' });
		writeEveryoneView(undefined, { scope: 'team/guide', reason: 'why' });
		expect(sessionStorage.getItem(EVERYONE_KEY)).toBeNull();
		writeEveryoneView('alice', { scope: 'team/guide', reason: 'why' });
		clearEveryoneView();
		expect(readEveryoneView('alice')).toBeNull();
	});

	it.each(['', 'not json', '[]', '{"user":"alice"}', '{"user":"alice","scope":"a/b","reason":""}', '{"user":1,"scope":"a/b","reason":"x"}', 'null'])(
		'reads nothing from damaged storage %j',
		(text) => {
			sessionStorage.setItem(EVERYONE_KEY, text);
			expect(readEveryoneView('alice')).toBeNull();
		}
	);

	it('does nothing when storage throws', () => {
		vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
			throw new Error('blocked');
		});
		vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
			throw new Error('full');
		});
		vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
			throw new Error('blocked');
		});
		expect(readEveryoneView('alice')).toBeNull();
		expect(() => writeEveryoneView('alice', { scope: 'a/b', reason: 'x' })).not.toThrow();
		expect(() => clearEveryoneView()).not.toThrow();
	});
});

describe('who asked', () => {
	it('says You for the own conversation, with or without an owner named', () => {
		expect(askerLabel('7987f764', true)).toBe('You');
		expect(askerLabel(undefined, true)).toBe('You');
	});

	it('names the owner of another caller\'s conversation', () => {
		expect(askerLabel('7987f764', false)).toBe('Owner 7987f764');
	});

	it('says You when no owner is named', () => {
		expect(askerLabel(undefined, false)).toBe('You');
		expect(askerLabel('', false)).toBe('You');
	});
});
