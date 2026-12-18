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
		expect(screen.getByText('named in spec.archetype')).toBeTruthy();
		expect(screen.queryByText('Archetype named')).toBeNull();
	});

	it('says the Moot default applies when the crew names none, and shows the recommendation', async () => {
		serve(crew({}, { archetype: 'panel', conditions: [cond('ArchetypeResolved', 'True', 'ArchetypeDefaulted', 'Name an archetype.')] }));
		render(Page);
		expect(await screen.findByText(/the Moot's default/)).toBeTruthy();
		expect(screen.getAllByText('Name an archetype.').length).toBeGreaterThan(0);
	});

	it('shows a crew whose archetype is not installed as not resolved, with the reason', async () => {
		serve(crew({ archetype: { name: 'gone' } }, { conditions: [cond('ArchetypeResolved', 'False', 'ArchetypeNotFound', 'gone is not installed')] }));
		render(Page);
		expect(await screen.findByText(/Not resolved yet/)).toBeTruthy();
		expect(screen.getByText('gone', { selector: '.mono' })).toBeTruthy();
		expect(screen.getAllByText('gone is not installed').length).toBeGreaterThan(0);
		expect(screen.queryByRole('link', { name: 'gone' })).toBeNull();
	});

	it('shows no resolution row for a crew the operator has not reached', async () => {
		serve(crew({}, {}));
		render(Page);
		await waitFor(() => expect(screen.getByText(/Not resolved yet/)).toBeTruthy());
		expect(screen.queryByText('Archetype resolved')).toBeNull();
	});

	it('says the archetype once, in the Status table', async () => {
		serve(crew({ archetype: { name: 'panel' } }, { archetype: 'panel' }));
		const { container } = render(Page);
		await screen.findByRole('link', { name: 'panel' });
		expect(container.querySelectorAll('a[href="/crewarchetypes/panel"]')).toHaveLength(1);
		const rows = [...container.querySelectorAll('tr th')].map((th) => th.textContent);
		expect(rows.filter((t) => t?.startsWith('Archetype'))).toEqual(['Archetype']);
	});

	it('lifts the cause of waiting for capacity into the header', async () => {
		const why = 'coordinator c is unschedulable: no model meets the requirements of phase=mulling';
		serve(crew({}, { phase: 'WaitingForCapacity', ready: true, conditions: [cond('CapacityAvailable', 'False', 'NoModelAvailable', why)] }));
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.detail-header .waiting-cause')?.textContent).toBe(why));
	});

	it('shows no cause in the header for a crew that can answer', async () => {
		serve(crew({}, { conditions: [cond('CapacityAvailable', 'True', 'Ok', 'ready')] }));
		const { container } = render(Page);
		await screen.findByText('the crew');
		expect(container.querySelector('.waiting-cause')).toBeNull();
	});
});

describe('the Crew page and its scheduling policy', () => {
	it('links the policy the crew names and shows what the operator said', async () => {
		serve(crew({ schedulingPolicyRef: 'shared' }, { conditions: [cond('SchedulingPolicyResolved', 'True', 'NamedPolicy', 'CrewSchedulingPolicy "shared" applies')] }));
		render(Page);
		const link = await screen.findByRole('link', { name: 'shared' });
		expect(link.getAttribute('href')).toBe('/crewschedulingpolicies/shared?namespace=team-a');
		expect(screen.getByText('named in spec.schedulingPolicyRef')).toBeTruthy();
		expect(screen.getAllByText('CrewSchedulingPolicy "shared" applies').length).toBeGreaterThan(0);
	});

	it('says none is named when the archetype default applies', async () => {
		serve(crew({}, { conditions: [cond('SchedulingPolicyResolved', 'True', 'ArchetypeDefault', 'CrewArchetype "panel" carries a default scheduling policy, which applies')] }));
		const { container } = render(Page);
		expect(await screen.findByText('none named')).toBeTruthy();
		expect(container.querySelector('a[href^="/crewschedulingpolicies/"]')).toBeNull();
	});

	it('does not link a named policy the operator did not find', async () => {
		serve(crew({ schedulingPolicyRef: 'gone' }, { conditions: [cond('SchedulingPolicyResolved', 'False', 'PolicyNotFound', 'gone is not in the crew namespace')] }));
		render(Page);
		expect(await screen.findByText('is not in this namespace')).toBeTruthy();
		expect(screen.queryByRole('link', { name: 'gone' })).toBeNull();
	});

	it('shows no scheduling row for a crew the operator has not reached', async () => {
		serve(crew({}, {}));
		const { container } = render(Page);
		await screen.findByText('the crew');
		expect([...container.querySelectorAll('tr th')].map((th) => th.textContent)).not.toContain('Scheduling policy');
	});
});
