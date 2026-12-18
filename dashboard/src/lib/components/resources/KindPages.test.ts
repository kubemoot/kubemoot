import { render, screen, waitFor } from '@testing-library/svelte';
import { createRawSnippet } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { page, setPageUrl } from '../../../../vitest-mocks/app-state.svelte.js';
import { crew, refresh } from '#lib/stores/index.js';
import KindDetailPage from './KindDetailPage.svelte';
import KindListPage from './KindListPage.svelte';

const object = (kind: string, namespace?: string) => ({
	apiVersion: 'kubemoot.ai/v1alpha1',
	kind,
	metadata: { name: 'demo', ...(namespace ? { namespace } : {}) },
	spec: {},
	status: { ready: true }
});

let calls: string[];

beforeEach(() => {
	calls = [];
	vi.stubGlobal('EventSource', class { addEventListener() {} close() {} });
	vi.stubGlobal(
		'fetch',
		vi.fn(async (input: string) => {
			calls.push(String(input));
			const path = String(input).split('?')[0];
			const body = path.endsWith('/demo') ? object('X', 'team-a') : { items: [object('X', 'team-a')] };
			return new Response(JSON.stringify(body), { status: 200 });
		})
	);
	page.params = { name: 'demo' };
});
afterEach(() => {
	vi.unstubAllGlobals();
	vi.useRealTimers();
});

describe('KindDetailPage', () => {
	it('reads a namespaced kind with its namespace', async () => {
		setPageUrl('/skills/demo?namespace=team-a');
		render(KindDetailPage, { plural: 'skills', route: '/skills/[name]', kind: 'Skill' });
		await waitFor(() => expect(calls).toContain('/api/kubemoot/skills/demo?namespace=team-a'));
	});

	it('reads a cluster-scoped kind with no namespace in the address', async () => {
		setPageUrl('/busaccesses/demo?namespace=team-a');
		render(KindDetailPage, { plural: 'busaccesses', route: '/busaccesses/[name]', kind: 'Bus access', clusterScoped: true });
		await waitFor(() => expect(calls.some((c) => c.startsWith('/api/kubemoot/busaccesses/demo'))).toBe(true));
		expect(calls.filter((c) => c.includes('/busaccesses/demo')).every((c) => !c.includes('namespace'))).toBe(true);
	});

	it('draws the body it is given in place of the facts', async () => {
		setPageUrl('/busaccesses/demo');
		const body = createRawSnippet(() => ({ render: () => '<p>my own body</p>' }));
		render(KindDetailPage, { plural: 'busaccesses', route: '/busaccesses/[name]', kind: 'Bus access', clusterScoped: true, body });
		expect(await screen.findByText('my own body')).toBeTruthy();
	});

	it('calls onReload when it loads and again on each refresh', async () => {
		vi.useFakeTimers({ toFake: ['Date'] });
		setPageUrl('/crewarchetypes/demo');
		const onReload = vi.fn();
		render(KindDetailPage, { plural: 'crewarchetypes', route: '/crewarchetypes/[name]', kind: 'Crew archetype', clusterScoped: true, onReload });
		await waitFor(() => expect(onReload).toHaveBeenCalledTimes(1));
		vi.setSystemTime(Date.now() + 5000);
		refresh.trigger();
		await waitFor(() => expect(onReload).toHaveBeenCalledTimes(2));
	});
});

describe('KindListPage', () => {
	it('links a cluster-scoped kind with no namespace and lists it whatever namespace is chosen', async () => {
		setPageUrl('/busaccesses');
		render(KindListPage, { plural: 'busaccesses', route: '/busaccesses', noun: 'bus accesses', appears: 'x.', clusterScoped: true });
		const link = (await screen.findByText('demo')).closest('a');
		expect(link?.getAttribute('href')).toBe('/busaccesses/demo');
	});

	it('links a namespaced kind with its namespace', async () => {
		setPageUrl('/skills');
		render(KindListPage, { plural: 'skills', route: '/skills', noun: 'skills', appears: 'x.' });
		const link = (await screen.findByText('demo')).closest('a');
		expect(link?.getAttribute('href')).toBe('/skills/demo?namespace=team-a');
	});
});

describe('KindListPage on a crew page', () => {
	const recruitment = (name: string, owner: string) => ({ ...object('Recruitment', 'team-a'), metadata: { name, namespace: 'team-a' }, spec: { crew: owner } });

	it('marks only the objects no crew owns as shared', async () => {
		crew.set('alpha');
		setPageUrl('/recruitments');
		vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ items: [recruitment('mine', 'alpha'), recruitment('theirs', 'beta')] }))));
		const view = render(KindListPage, { plural: 'recruitments', route: '/recruitments', noun: 'recruitments', appears: '' });
		await waitFor(() => expect(screen.getByText('mine')).toBeTruthy());
		expect(screen.queryByText('theirs')).toBeNull();
		expect(view.container.textContent).not.toContain('shared');
		crew.set('');
	});

	it('lists a skill under any crew, marked shared', async () => {
		crew.set('alpha');
		setPageUrl('/skills');
		render(KindListPage, { plural: 'skills', route: '/skills', noun: 'skills', appears: '' });
		await waitFor(() => expect(screen.getByText('shared')).toBeTruthy());
		crew.set('');
	});
});
