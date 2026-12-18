import { beforeEach, describe, expect, it } from 'vitest';
import { isFlag, isText, oneOf, StickyChoice } from './sticky-choice.svelte.js';

beforeEach(() => localStorage.clear());

describe('StickyChoice', () => {
	it('opens on the default, remembers a set value and restores it in a new instance', () => {
		const a = new StickyChoice('t1', false, isFlag);
		expect(a.value).toBe(false);
		a.set(true);
		const b = new StickyChoice('t1', false, isFlag);
		expect(b.value).toBe(false);
		b.restore();
		expect(b.value).toBe(true);
	});

	it('ignores an entry the page does not accept, and one that is not JSON', () => {
		localStorage.setItem('kubemoot-dashboard-choice-t2', '"zzz"');
		const a = new StickyChoice('t2', 'all', oneOf(['all', 'base']));
		a.restore();
		expect(a.value).toBe('all');
		localStorage.setItem('kubemoot-dashboard-choice-t2', '{not json');
		a.restore();
		expect(a.value).toBe('all');
	});

	it('keeps text of a sane length only', () => {
		expect(isText('abc')).toBe(true);
		expect(isText('x'.repeat(201))).toBe(false);
		expect(isText(3)).toBe(false);
	});
});
