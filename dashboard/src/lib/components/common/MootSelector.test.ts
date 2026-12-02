import { fireEvent, render, waitFor } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { beforeEach, describe, expect, it } from 'vitest';
import type { CrewEntry } from '#lib/crew-display-name.js';
import type { MootEntry } from '#lib/moot-directory.js';
import { crew, namespace } from '#lib/stores/index.js';
import { page, setPageUrl } from '../../../../vitest-mocks/app-state.svelte';
import MootSelector from './MootSelector.svelte';

const moots: MootEntry[] = [
	{ namespace: 'team-a', noMoot: false, canListAll: false },
	{ namespace: 'plain', noMoot: true, canListAll: false }
];
const crews: CrewEntry[] = [
	{ namespace: 'team-a', crew: 'alpha', displayName: 'Alpha' },
	{ namespace: 'team-a', crew: 'beta', displayName: 'Beta Team' },
	{ namespace: 'plain', crew: 'solo', displayName: 'solo' }
];

const options = (container: HTMLElement, id: string) => [...container.querySelectorAll(`#${id} option`)] as HTMLOptionElement[];
const select = (container: HTMLElement, id: string) => container.querySelector(`#${id}`) as HTMLSelectElement;

beforeEach(() => {
	namespace.set('');
	crew.set('');
	setPageUrl('/dashboard/conversations');
});

describe('the Moot and Crew selectors', () => {
	it('lists each Moot by its namespace and marks a namespace that has none, with no All', () => {
		const { container } = render(MootSelector, { props: { moots, crews } });
		expect(options(container, 'moot-select').map((o) => o.textContent)).toEqual(['team-a', 'plain (no Moot)']);
		expect(container.textContent).not.toMatch(/All crews|All Moots/);
	});

	it('chooses the first Moot and its first crew, and lists only the crews of that Moot', async () => {
		const { container } = render(MootSelector, { props: { moots, crews } });
		await waitFor(() => expect(get(namespace)).toBe('team-a'));
		expect(get(crew)).toBe('alpha');
		expect(options(container, 'crew-select').map((o) => o.textContent)).toEqual(['Alpha', 'Beta Team']);
	});

	it('narrows the crews when another Moot is chosen, and chooses its first crew', async () => {
		const { container } = render(MootSelector, { props: { moots, crews } });
		await waitFor(() => expect(get(namespace)).toBe('team-a'));
		select(container, 'moot-select').value = 'plain';
		await fireEvent.change(select(container, 'moot-select'));
		expect(get(namespace)).toBe('plain');
		expect(get(crew)).toBe('solo');
		await waitFor(() => expect(options(container, 'crew-select').map((o) => o.textContent)).toEqual(['solo']));
	});

	it('chooses another crew of the same Moot', async () => {
		const { container } = render(MootSelector, { props: { moots, crews } });
		await waitFor(() => expect(get(namespace)).toBe('team-a'));
		select(container, 'crew-select').value = 'beta';
		await fireEvent.change(select(container, 'crew-select'));
		expect(get(crew)).toBe('beta');
		expect(get(namespace)).toBe('team-a');
	});

	it('shows a person with rights in one namespace only that Moot and its crews', async () => {
		const one = [moots[0]];
		const { container } = render(MootSelector, { props: { moots: one, crews: crews.slice(0, 2) } });
		expect(options(container, 'moot-select').map((o) => o.textContent)).toEqual(['team-a']);
		await waitFor(() => expect(get(crew)).toBe('alpha'));
	});

	it('gives way to the first Moot when the remembered one is no longer readable', async () => {
		namespace.set('kube-system');
		crew.set('ghost');
		render(MootSelector, { props: { moots, crews } });
		await waitFor(() => expect(get(namespace)).toBe('team-a'));
		expect(get(crew)).toBe('alpha');
	});

	it('takes the choice in the address over the remembered one, and keeps it in the address', async () => {
		namespace.set('team-a');
		setPageUrl('/dashboard/conversations?q=gpu&moot=plain&crew=solo');
		render(MootSelector, { props: { moots, crews } });
		await waitFor(() => expect(get(namespace)).toBe('plain'));
		expect(get(crew)).toBe('solo');
		expect(page.url.search).toBe('?q=gpu&moot=plain&crew=solo');
	});

	it('writes the choice into an address that has none', async () => {
		render(MootSelector, { props: { moots, crews } });
		await waitFor(() => expect(page.url.search).toBe('?moot=team-a&crew=alpha'));
	});

	it('says there is no Moot to read, and offers no selector, for a person who may read none', () => {
		const { container } = render(MootSelector, { props: { moots: [], crews: [] } });
		expect(container.querySelector('select')).toBeNull();
		expect(container.textContent).toContain('No Moot you may read');
		expect(get(namespace)).toBe('');
	});

	it('shows a loading state instead of the selectors', () => {
		const { container } = render(MootSelector, { props: { moots: [], crews: [], loading: true } });
		expect(container.querySelector('select')).toBeNull();
		expect(container.textContent).toContain('Loading...');
	});
});

describe('the width of the selectors', () => {
	it('sizes each menu to its longest option so a name is not cut short', () => {
		const { container } = render(MootSelector, { props: { moots, crews } });
		expect(select(container, 'moot-select').style.width).toBe('21ch');
		expect(select(container, 'crew-select').style.width).toBe('15ch');
	});
});
