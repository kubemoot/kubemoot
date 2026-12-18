import { render } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import Sidebar from '#lib/components/layout/Sidebar.svelte';
import { KIND_VIEWS } from '#lib/kind-views.js';
import { KUBEMOOT_KINDS } from '#lib/kubemoot-kinds.js';
import { PAGE_DEFINITIONS } from '#lib/page-definitions.js';

// Order follows containment everywhere (Jonathan, 2026-12-18): a Moot comes before a Crew, and a Crew before an Agent.
const before = (list: readonly string[], first: string, second: string) => {
	expect(list, first).toContain(first);
	expect(list, second).toContain(second);
	expect(list.indexOf(first), `${first} before ${second}`).toBeLessThan(list.indexOf(second));
};

describe('containment order: Moot, then Crew, then Agent', () => {
	it('orders the sidebar menu items', () => {
		const { container } = render(Sidebar, { version: '0.1.0' });
		const labels = [...container.querySelectorAll('a.nav-link')].map((a) => a.textContent?.trim() ?? '');
		before(labels, 'Moots', 'Crews');
		before(labels, 'Crews', 'Agents');
		before(labels, 'Moot archetypes', 'Crew archetypes');
	});

	it.each([
		['page definitions', Object.keys(PAGE_DEFINITIONS)],
		['kind views', Object.keys(KIND_VIEWS)],
		['kinds', Object.keys(KUBEMOOT_KINDS)]
	])('orders the %s', (_name, keys) => {
		const at = (key: string) => keys.findIndex((k) => k.replace(/^\//, '') === key);
		const pairs: [string, string][] = [
			['mootarchetypes', 'crewarchetypes']
		];
		for (const [first, second] of pairs) expect(at(first), `${first} before ${second}`).toBeLessThan(at(second));
	});

	it('orders the page definitions of a Moot, a Crew and an Agent', () => {
		const routes = Object.keys(PAGE_DEFINITIONS);
		before(routes, '/moot', '/crews');
		before(routes, '/crews', '/agents');
	});
});
