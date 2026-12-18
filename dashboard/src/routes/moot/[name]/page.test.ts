import { render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { page, setPageUrl } from '../../../../vitest-mocks/app-state.svelte.js';
import Page from './+page.svelte';

const moot = (spec: object, status: object) => ({
	apiVersion: 'kubemoot.ai/v1alpha1',
	kind: 'Moot',
	metadata: { name: 'pilot' },
	spec,
	status: { namespace: 'team-a', conditions: [{ type: 'Ready', status: 'True', reason: '', message: '', lastTransitionTime: '' }], ...status }
});

const serve = (body: unknown) => vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(body), { status: 200 })));

beforeEach(() => {
	setPageUrl('/moot/pilot');
	page.params = { name: 'pilot' };
});
afterEach(() => vi.unstubAllGlobals());

describe('the Moot page and its archetypes', () => {
	it('links the Moot archetype that applies, the crew archetypes it allows, and the operator message', async () => {
		serve(
			moot(
				{ archetype: { name: 'commons' }, allowedCrewArchetypes: ['panel', 'jury'] },
				{ archetype: 'commons', conditions: [{ type: 'ArchetypeResolved', status: 'True', reason: 'ArchetypeNamed', message: 'spec.archetype names commons', lastTransitionTime: '' }] }
			)
		);
		render(Page);
		const applies = await screen.findByRole('link', { name: 'commons' });
		expect(applies.getAttribute('href')).toBe('/mootarchetypes/commons');
		expect(screen.getByRole('link', { name: 'panel' }).getAttribute('href')).toBe('/crewarchetypes/panel');
		expect(screen.getByRole('link', { name: 'jury' })).toBeTruthy();
		expect(screen.getByText('spec.archetype names commons')).toBeTruthy();
	});

	it('says any crew archetype is allowed when none is listed, and the install default applies when none is named', async () => {
		serve(moot({}, { archetype: 'commons' }));
		render(Page);
		await screen.findByText('Any');
		expect(screen.getByText(/None: the install default applies/)).toBeTruthy();
		expect(screen.queryByText('Archetype resolved')).toBeNull();
	});

	it('says the archetype is not resolved yet before the operator has set it', async () => {
		serve(moot({}, {}));
		render(Page);
		expect(await screen.findByText('Not resolved yet')).toBeTruthy();
	});
});
