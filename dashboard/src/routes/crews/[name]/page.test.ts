import { render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { page, setPageData, setPageUrl } from '../../../../vitest-mocks/app-state.svelte.js';
import Page from './+page.svelte';

const crew = (spec: object, status: object) => ({
	apiVersion: 'kubemoot.ai/v1alpha1',
	kind: 'Crew',
	metadata: { name: 'alpha', namespace: 'team-a', uid: 'u' },
	spec: { description: 'the crew', ...spec },
	status: { phase: 'Ready', ready: true, ...status }
});

const cond = (type: string, status: string, reason: string, message: string) => ({ type, status, reason, message, lastTransitionTime: '' });

function serve(body: unknown) {
	vi.stubGlobal(
		'fetch',
		vi.fn(async (url: string) => new Response(JSON.stringify(String(url).includes('/crews/alpha') ? body : { items: [] }), { status: 200 }))
	);
}

beforeEach(() => {
	setPageData({});
	setPageUrl('/crews/alpha?namespace=team-a');
	page.params = { name: 'alpha' };
});
afterEach(() => vi.unstubAllGlobals());

describe('the Crew page and its archetype', () => {
	it('links the archetype that applies and shows what the operator said about resolving it', async () => {
		serve(crew({ archetype: { name: 'panel' } }, { archetype: 'panel', conditions: [cond('ArchetypeResolved', 'True', 'ArchetypeNamed', 'spec.archetype names panel')] }));
		render(Page);
		const link = await screen.findByRole('link', { name: 'panel' });
		expect(link.getAttribute('href')).toBe('/crewarchetypes/panel');
		expect(screen.getAllByText('spec.archetype names panel').length).toBeGreaterThan(0);
		expect(screen.getByText('Archetype named')).toBeTruthy();
	});

	it('says the Moot default applies when the crew names none, and shows the recommendation', async () => {
		serve(crew({}, { archetype: 'panel', conditions: [cond('ArchetypeResolved', 'True', 'ArchetypeDefaulted', 'Name an archetype.')] }));
		render(Page);
		await screen.findByText(/None: the Moot's default applies/);
		expect(screen.getAllByText('Name an archetype.').length).toBeGreaterThan(0);
	});

	it('shows a crew whose archetype is not installed as not resolved, with the reason', async () => {
		serve(crew({ archetype: { name: 'gone' } }, { conditions: [cond('ArchetypeResolved', 'False', 'ArchetypeNotFound', 'gone is not installed')] }));
		render(Page);
		await screen.findByText('Not resolved yet');
		expect(screen.getAllByText('gone is not installed').length).toBeGreaterThan(0);
		expect(screen.queryByRole('link', { name: 'gone' })).toBeNull();
	});

	it('shows no resolution row for a crew the operator has not reached', async () => {
		serve(crew({}, {}));
		render(Page);
		await waitFor(() => expect(screen.getByText('Not resolved yet')).toBeTruthy());
		expect(screen.queryByText('Archetype resolved')).toBeNull();
	});
});
