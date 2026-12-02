import { afterEach, describe, expect, it, vi } from 'vitest';
import { loadCollapsed, saveCollapsed } from './list-collapse';

afterEach(() => {
	vi.unstubAllGlobals();
	localStorage.clear();
});

describe('the remembered list collapse', () => {
	it('shows the list until the viewer collapses it, per page', () => {
		expect(loadCollapsed('/discussions')).toBe(false);
		saveCollapsed('/discussions', true);
		expect(loadCollapsed('/discussions')).toBe(true);
		expect(loadCollapsed('/conversations')).toBe(false);
		saveCollapsed('/discussions', false);
		expect(loadCollapsed('/discussions')).toBe(false);
	});

	it('reads anything but "true" as shown', () => {
		localStorage.setItem('kubemoot-dashboard-list-collapsed-moot', 'yes');
		expect(loadCollapsed('/discussions')).toBe(false);
	});

	it('does nothing when storage refuses or is missing', () => {
		vi.stubGlobal('localStorage', {
			getItem: () => {
				throw new Error('blocked');
			},
			setItem: () => {
				throw new Error('full');
			}
		});
		expect(loadCollapsed('/discussions')).toBe(false);
		expect(() => saveCollapsed('/discussions', true)).not.toThrow();
		vi.stubGlobal('localStorage', undefined);
		expect(loadCollapsed('/discussions')).toBe(false);
		expect(() => saveCollapsed('/discussions', true)).not.toThrow();
	});
});
