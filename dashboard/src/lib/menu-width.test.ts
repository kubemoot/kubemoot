import { describe, expect, it } from 'vitest';
import { menuWidth } from './menu-width';

describe('menuWidth', () => {
	it('fits the longest label with room for the arrow', () => {
		expect(menuWidth(['crew-oguide', 'a'])).toBe('17ch');
	});

	it('has a floor for an empty list and a cap for a very long name', () => {
		expect(menuWidth([])).toBe('6ch');
		expect(menuWidth(['x'.repeat(200)])).toBe('46ch');
	});
});
