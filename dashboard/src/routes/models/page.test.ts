import { render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';
import { canListAcrossNamespaces, catalogAccess, resourceScope } from '#lib/stores/index.js';
import { setPageData } from '../../../vitest-mocks/app-state.svelte.js';
import Page from './+page.svelte';

const model = { apiVersion: 'kubemoot.ai/v1alpha1', kind: 'Model', metadata: { name: 'qwen-coder', namespace: 'kubemoot', creationTimestamp: '2026-11-21T10:00:00Z' }, spec: { model: 'qwen', serverRef: 'vllm' }, status: { state: 'Available' } };

/** The list endpoints answer by namespace: the catalog lives in kubemoot, the crew namespace holds none. */
function stubCluster() {
	const asked: string[] = [];
	vi.stubGlobal('fetch', vi.fn(async (url: string) => {
		asked.push(url);
		const inCatalog = url.includes('/api/kubemoot/models?namespace=kubemoot');
		return new Response(JSON.stringify({ items: inCatalog ? [model] : [] }), { status: 200 });
	}));
	vi.stubGlobal('EventSource', class { close() {} addEventListener() {} onmessage = null; });
	return asked;
}

beforeEach(() => {
	setPageData({ user: { username: 'alice' } });
	canListAcrossNamespaces.set(false);
	catalogAccess.set({ namespace: 'kubemoot', kinds: [] });
});
afterEach(() => vi.unstubAllGlobals());

describe('the Models page of a one-namespace person', () => {
	it('lists the shared models when the person may read the catalog and the scope is the operator namespace', async () => {
		stubCluster();
		catalogAccess.set({ namespace: 'kubemoot', kinds: ['models', 'modelservers'] });
		resourceScope.set({ state: 'ready', namespace: 'kubemoot' });
		render(Page);
		await screen.findByText('qwen-coder');
		expect(get(resourceScope)).toEqual({ state: 'ready', namespace: 'kubemoot' });
	});

	it('says plainly that the catalog is not readable when the person has no catalog read', async () => {
		stubCluster();
		resourceScope.set({ state: 'ready', namespace: 'crew-oguide' });
		render(Page);
		await waitFor(() => expect(screen.getByText('The shared catalog of models is not readable with your access.')).toBeTruthy());
		expect(screen.queryByText(/No models found in namespace/)).toBeNull();
	});

	it('keeps the usual empty message for a person who may list across namespaces', async () => {
		stubCluster();
		canListAcrossNamespaces.set(true);
		resourceScope.set({ state: 'ready', namespace: 'crew-oguide' });
		render(Page);
		await waitFor(() => expect(screen.getByText(/No models found in namespace/)).toBeTruthy());
	});
});
