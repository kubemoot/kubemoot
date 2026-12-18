import { describe, expect, it } from 'vitest';
import { scopeOfRoute } from './page-definitions';
import { routeSection } from './route-section';

describe('routeSection', () => {
	it('is the first segment of a route id', () => {
		expect(routeSection('/agents/[name]')).toBe('agents');
		expect(routeSection('/nodes')).toBe('nodes');
	});

	it('is empty for the root route', () => {
		expect(routeSection('/')).toBe('');
	});

	it('skips route groups', () => {
		expect(routeSection('/(app)/config')).toBe('config');
	});

	it('is null when no route matched', () => {
		expect(routeSection(null)).toBeNull();
	});
});

describe('the top bar by page scope', () => {
	it('has the Moot and Crew selectors on the Overview and on crew-scoped pages', () => {
		for (const id of ['/', '/discussions', '/conversations', '/agents/[name]', '/recruitments']) expect(scopeOfRoute(id)).toBe('crew');
	});

	it('has no crew selector on the pages that are not crew-scoped', () => {
		for (const id of ['/nodes', '/config', '/operator', '/busaccesses', '/crewarchetypes', '/mootarchetypes']) {
			expect(scopeOfRoute(id)).not.toBe('crew');
		}
	});

	it('has no filter on an error page or a redirect', () => {
		expect(scopeOfRoute(null)).toBe('none');
		expect(scopeOfRoute('/messages')).toBe('none');
	});
});
