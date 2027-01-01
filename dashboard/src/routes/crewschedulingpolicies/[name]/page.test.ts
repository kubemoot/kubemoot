import { render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { page, setPageData, setPageUrl } from '../../../../vitest-mocks/app-state.svelte.js';
import Page from './+page.svelte';

const policy = {
	apiVersion: 'kubemoot.ai/v1alpha1',
	kind: 'CrewSchedulingPolicy',
	metadata: { name: 'shared', namespace: 'team-a', uid: 'u' },
	spec: { rules: [{ phase: 'mulling' }], crewRef: 'old' },
	status: {}
};
const crew = (name: string, ref?: string, ns = 'team-a') => ({
	apiVersion: 'kubemoot.ai/v1alpha1',
	kind: 'Crew',
	metadata: { name, namespace: ns },
	spec: ref ? { schedulingPolicyRef: ref } : {}
});

function serve(crews: object[] | Error) {
	vi.stubGlobal(
		'fetch',
		vi.fn(async (url: string) => {
			const u = String(url);
			if (u.includes('/api/kubemoot/crews?')) {
				return crews instanceof Error
					? new Response(JSON.stringify({ error: crews.message }), { status: 403 })
					: new Response(JSON.stringify({ items: crews }), { status: 200 });
			}
			return new Response(JSON.stringify(policy), { status: 200 });
		})
	);
}

beforeEach(() => {
	setPageData({});
	setPageUrl('/crewschedulingpolicies/shared?namespace=team-a');
	page.params = { name: 'shared' };
});
afterEach(() => vi.unstubAllGlobals());

describe('the scheduling policy page and the crews that use it', () => {
	it('lists the crews that name the policy, as links, and reads no crewRef', async () => {
		serve([crew('beta', 'shared'), crew('alpha', 'shared'), crew('gamma', 'other'), crew('delta')]);
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('ul.used-by a')).toHaveLength(2));
		const links = [...container.querySelectorAll('ul.used-by a')];
		expect(links.map((a) => a.getAttribute('href'))).toEqual(['/crews/alpha?namespace=team-a', '/crews/beta?namespace=team-a']);
		expect(screen.queryByText('old')).toBeNull();
	});

	it('says no crew names the policy when none does', async () => {
		serve([crew('alpha')]);
		render(Page);
		expect(await screen.findByText(/No crew names this policy/)).toBeTruthy();
	});

	it('says why the crews could not be read and still shows the policy', async () => {
		serve(new Error('you may not list crews'));
		render(Page);
		expect(await screen.findByText('you may not list crews')).toBeTruthy();
		expect(screen.getByText('Phases with rules')).toBeTruthy();
	});
});
