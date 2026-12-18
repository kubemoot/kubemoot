import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import Sidebar from './Sidebar.svelte';
import { PAGE_DEFINITIONS, menuLabel, type PageRoute } from '#lib/page-definitions.js';

afterEach(() => {
	vi.useRealTimers();
	document.body.replaceChildren();
});

function navLinks(): HTMLAnchorElement[] {
	return screen.getAllByRole('link').filter((a) => a.classList.contains('nav-link')) as HTMLAnchorElement[];
}

describe('Sidebar menu items', () => {
	it('names every menu item after a page, with no tooltip, since the label says what it opens', () => {
		render(Sidebar);
		const links = navLinks();
		expect(links.length).toBeGreaterThan(15);
		const known = Object.keys(PAGE_DEFINITIONS) as PageRoute[];
		for (const link of links) {
			const label = link.textContent?.trim() ?? '';
			expect(known.find((r) => !r.includes('[') && menuLabel(r) === label), `no page for menu item ${label}`).toBeTruthy();
			expect(link.getAttribute('aria-describedby')).toBeNull();
		}
	});

	it('shows no tooltip on focus or after a hover pause', async () => {
		vi.useFakeTimers();
		render(Sidebar);
		const link = screen.getByRole('link', { name: 'Agents' });
		await fireEvent.focus(link);
		await fireEvent.mouseEnter(link);
		await vi.advanceTimersByTimeAsync(2000);
		expect(document.querySelector('[role="tooltip"][data-open]')).toBeNull();
		expect(link.getAttribute('aria-describedby')).toBeNull();
	});
});

describe('Sidebar order and names', () => {
	it('lists Conversations, Discussions and Moot, under Messaging', () => {
		render(Sidebar, { version: '0.1.0' });
		const all = [...document.querySelectorAll('nav li')].map((li) => li.textContent?.trim());
		const at = all.indexOf('Messaging');
		expect(all.slice(at, at + 4)).toEqual(['Messaging', 'Conversations', 'Discussions', 'Moot']);
	});

	it('points Discussions at /discussions and the Moot at /moot', () => {
		render(Sidebar, { version: '0.1.0' });
		const links = navLinks();
		expect(links.find((a) => a.textContent?.trim() === 'Discussions')?.getAttribute('href')).toBe('/discussions');
		expect(links.find((a) => a.textContent?.trim() === 'Moot')?.getAttribute('href')).toBe('/moot');
	});
});

describe('Sidebar groups the pages of the declared kinds', () => {
	const sections = () => {
		render(Sidebar, { version: '0.1.0' });
		const groups: Record<string, string[]> = {};
		let current = '';
		for (const li of document.querySelectorAll('nav li')) {
			const text = li.textContent?.trim() ?? '';
			if (li.classList.contains('nav-section')) {
				current = text;
				groups[current] = [];
			}
			else groups[current]?.push(text);
		}
		return groups;
	};

	it('puts the Moot archetypes and Recruitments with the Moot, the Crew archetypes, Skills and Scheduling with the crews', () => {
		const groups = sections();
		expect(groups.Messaging).toEqual(expect.arrayContaining(['Moot', 'Moot archetypes', 'Recruitments']));
		expect(groups.Crews).toEqual(expect.arrayContaining(['Crews', 'Agents', 'Prompts', 'Crew archetypes', 'Skills', 'Scheduling']));
	});

	it('puts the Rerankers with the models, and the Notifications and Bus access with the system', () => {
		const groups = sections();
		expect(groups.Models).toContain('Rerankers');
		expect(groups.System).toEqual(expect.arrayContaining(['Notifications', 'Bus access']));
	});

	it('opens each new page from its menu item', () => {
		render(Sidebar, { version: '0.1.0' });
		const hrefs = Object.fromEntries(navLinks().map((a) => [a.textContent?.trim(), a.getAttribute('href')]));
		expect(hrefs).toMatchObject({
			'Moot archetypes': '/mootarchetypes',
			Recruitments: '/recruitments',
			'Crew archetypes': '/crewarchetypes',
			Skills: '/skills',
			Scheduling: '/crewschedulingpolicies',
			Rerankers: '/rerankmodels',
			Notifications: '/notificationsinks',
			'Bus access': '/busaccesses'
		});
	});
});
