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
const found: MootRow = { namespace: 'team-a', state: 'found', doorAddress: 'https://moot-door.team-a.svc', crews: ['alpha', 'beta'], conditions: conditions('account not yet signed') as MootRow['conditions'] };
const bare = (namespace: string, state: MootRow['state']): MootRow => ({ namespace, state, doorAddress: '', crews: ['solo'], conditions: [] });

function serve(rows: MootRow[], status = 200) {
	vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(status === 200 ? { moots: rows } : { error: 'Failed to list Moots' }), { status })));
}

beforeEach(() => undefined);
afterEach(() => vi.unstubAllGlobals());

describe('the Moot page', () => {
	it('lists each readable Moot with its door address, crews and the four conditions, the bus message shown', async () => {
		serve([found]);
		render(Page);
		const card = await screen.findByRole('region', { name: 'Moot of team-a' });
		expect(card.textContent).toContain('https://moot-door.team-a.svc');
		expect(card.textContent).toContain('alpha');
		expect(card.textContent).toContain('beta');
		const types = [...card.querySelectorAll('.condition .type')].map((e) => e.textContent);
		expect(types).toEqual(['Ready', 'Authentication', 'Bus', 'Store']);
		expect(card.textContent).toContain('account not yet signed');
		expect(card.textContent).not.toContain('ok');
	});

	it('says a namespace has no Moot, a Moot the person may not read, and one that could not be read, each in words', async () => {
		serve([bare('plain', 'none'), bare('locked', 'denied'), bare('down', 'error')]);
		render(Page);
		expect((await screen.findByRole('region', { name: 'Moot of plain' })).textContent).toContain('has no Moot');
		expect(screen.getByRole('region', { name: 'Moot of locked' }).textContent).toContain('may not read the Moot');
		expect(screen.getByRole('region', { name: 'Moot of down' }).textContent).toContain('could not be read');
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
