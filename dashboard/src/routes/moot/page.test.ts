import { render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { MootRow } from '#lib/moot-directory.js';
import Page from './+page.svelte';

const conditions = (bus: string) => [
	{ type: 'Ready', status: 'True', message: '' },
	{ type: 'Authentication', status: 'True', message: 'ok' },
	{ type: 'Bus', status: 'False', message: bus },
	{ type: 'Store', status: 'Unknown', message: '' }
];
const found: MootRow = { name: 'pilot', namespace: 'team-a', state: 'found', doorAddress: 'https://moot-door.team-a.svc', crews: ['alpha', 'beta'], conditions: conditions('account not yet signed') as MootRow['conditions'] };
const bare = (namespace: string, state: MootRow['state']): MootRow => ({ name: namespace, namespace, state, doorAddress: '', crews: ['solo'], conditions: [] });

function serve(rows: MootRow[], status = 200) {
	vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(status === 200 ? { moots: rows } : { error: 'Failed to list Moots' }), { status })));
}

beforeEach(() => undefined);
afterEach(() => vi.unstubAllGlobals());

describe('the Moot page', () => {
	it('lists each readable Moot with its door address, crews and the four conditions, the bus message shown', async () => {
		serve([found]);
		render(Page);
		const card = await screen.findByRole('region', { name: 'Moot pilot' });
		expect(card.textContent).toContain('https://moot-door.team-a.svc');
		expect(card.textContent).toContain('team-a'); // the namespace, named otherwise than the Moot
		expect(card.textContent).toContain('alpha');
		expect(card.textContent).toContain('beta');
		const types = [...card.querySelectorAll('.condition .type')].map((e) => e.textContent);
		expect(types).toEqual(['Ready', 'Authentication', 'Bus', 'Store']);
		expect(card.textContent).toContain('account not yet signed');
		expect(card.textContent).not.toContain('ok');
	});

	it('links a found Moot to its page, and leaves a namespace with no Moot object plain', async () => {
		serve([found, bare('empty', 'denied')]);
		render(Page);
		const card = await screen.findByRole('region', { name: 'Moot pilot' });
		expect(card.querySelector('h2 a')?.getAttribute('href')).toBe('/moot/pilot');
		expect(screen.getByRole('region', { name: 'Moot empty' }).querySelector('h2 a')).toBeNull();
	});

	it('opens a found Moot from a click anywhere on its card, and sends a crew link to the crew', async () => {
		serve([found, bare('empty', 'denied')]);
		render(Page);
		const card = await screen.findByRole('region', { name: 'Moot pilot' });
		expect(card.classList.contains('card-stretch')).toBe(true);
		const title = card.querySelector('h2 a.stretched-link');
		expect(title?.getAttribute('href')).toBe('/moot/pilot');
		const crew = [...card.querySelectorAll('a.crew')];
		expect(crew.length).toBeGreaterThan(0);
		for (const link of crew) {
			expect(link.classList.contains('card-inner')).toBe(true);
			expect(link.getAttribute('href')).toMatch(/^\/crews\//);
		}
	});

	it('gives a Moot that has no page no overlay and no link', async () => {
		serve([bare('empty', 'denied')]);
		render(Page);
		const card = await screen.findByRole('region', { name: 'Moot empty' });
		expect(card.classList.contains('card-stretch')).toBe(false);
		expect(card.querySelector('h2 a')).toBeNull();
	});

	it('says a Moot the person may not read, and one that could not be read, each in words, and never that a namespace has no Moot', async () => {
		serve([bare('locked', 'denied'), bare('down', 'error')]);
		const { container } = render(Page);
		expect((await screen.findByRole('region', { name: 'Moot locked' })).textContent).toContain('may not list Moots');
		expect(container.textContent).not.toContain('has no Moot');
		expect(screen.getByRole('region', { name: 'Moot down' }).textContent).toContain('could not be listed');
	});

	it('says so for a person who may read no namespace, and shows a failure as an error', async () => {
		serve([]);
		const first = render(Page);
		await waitFor(() => expect(first.container.textContent).toContain('No namespace with crews'));
		first.unmount();
		serve([], 500);
		render(Page);
		expect((await screen.findByRole('alert')).textContent).toContain('Failed to list Moots');
	});
});
