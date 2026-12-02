import { fireEvent, render, waitFor } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { beforeEach, describe, expect, it } from 'vitest';
import { LOADING_SCOPE } from '#lib/resource-namespace.js';
import { resourceNamespace, resourceScope } from '#lib/stores/index.js';
import { setPageUrl } from '../../../../vitest-mocks/app-state.svelte';
import NamespaceMenu from './NamespaceMenu.svelte';

const options = (container: HTMLElement) => [...container.querySelectorAll('#namespace-select option')].map((o) => (o as HTMLOptionElement).textContent);
const select = (container: HTMLElement) => container.querySelector('#namespace-select') as HTMLSelectElement;

beforeEach(() => {
	resourceScope.set(LOADING_SCOPE);
	setPageUrl('/dashboard/mcpservers');
});

describe('the namespace menu of the resource pages', () => {
	it('gives a person who may list across namespaces All namespaces by default, then each readable one', async () => {
		const { container } = render(NamespaceMenu, { props: { readable: ['team-a', 'team-b'], canListAll: true } });
		await waitFor(() => expect(get(resourceScope)).toEqual({ state: 'ready', namespace: '' }));
		expect(options(container)).toEqual(['All namespaces', 'team-a', 'team-b']);
		expect(select(container).value).toBe('');
	});

	it('gives a one-namespace person their namespace, no All entry and no cluster-wide choice', async () => {
		const { container } = render(NamespaceMenu, { props: { readable: ['team-guide'], canListAll: false } });
		await waitFor(() => expect(get(resourceNamespace)).toBe('team-guide'));
		expect(get(resourceScope)).toEqual({ state: 'ready', namespace: 'team-guide' });
		expect(options(container)).toEqual(['team-guide']);
	});

	it('lets the namespace in the address win', async () => {
		setPageUrl('/dashboard/mcpservers?namespace=team-b');
		const { container } = render(NamespaceMenu, { props: { readable: ['team-a', 'team-b'], canListAll: true } });
		await waitFor(() => expect(get(resourceNamespace)).toBe('team-b'));
		expect(select(container).value).toBe('team-b');
	});

	it('keeps a choice made in the menu', async () => {
		const { container } = render(NamespaceMenu, { props: { readable: ['team-a', 'team-b'], canListAll: true } });
		await waitFor(() => expect(get(resourceScope).state).toBe('ready'));
		await fireEvent.change(select(container), { target: { value: 'team-a' } });
		await waitFor(() => expect(get(resourceNamespace)).toBe('team-a'));
		await Promise.resolve();
		expect(get(resourceNamespace)).toBe('team-a');
	});

	it('says so when the person may read no namespace, and settles nothing', async () => {
		const { container } = render(NamespaceMenu, { props: { readable: [], canListAll: false } });
		await waitFor(() => expect(get(resourceScope)).toEqual({ state: 'none' }));
		expect(container.textContent).toContain('No namespace you may read');
	});

	it('waits for the directory before settling anything', () => {
		render(NamespaceMenu, { props: { readable: [], canListAll: false, loading: true } });
		expect(get(resourceScope)).toEqual(LOADING_SCOPE);
	});
});
