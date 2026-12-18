import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { setPageUrl } from '../../../vitest-mocks/app-state.svelte.js';
import Page from './+page.svelte';

const module = (name: string, layer: string, spec: Record<string, unknown>, labels: Record<string, string> = {}) => ({
	apiVersion: 'kubemoot.ai/v1alpha1',
	kind: 'PromptModule',
	metadata: { name, namespace: 'kubemoot', labels: { 'kubemoot.ai/layer': layer, ...labels } },
	spec
});

const MODULES = [
	module('z-crew', 'crew', { file: 'z.md', use: 'turn', order: 1, content: 'z words' }),
	module('a-base', 'base', { file: 'a.md', use: 'system', order: 50, content: '---\ndescription: "First line one"\n---\nbody' }),
	module('m-arch', 'crew-archetype', { file: 'm.md', use: 'turn', order: 5, content: 'm' }, { 'kubemoot.ai/archetype': 'panel', 'kubemoot.ai/role': 'coordinator' }),
	module('legacy-one', 'crew', { order: 9, content: 'DEFINE DOMAIN x\nDESCRIPTION Old style' })
];

beforeEach(() => {
	localStorage.clear();
	setPageUrl('/promptmodules');
	vi.stubGlobal('EventSource', class { addEventListener() {} close() {} });
	vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ items: MODULES }), { status: 200 })));
});
afterEach(() => vi.unstubAllGlobals());

const names = (container: HTMLElement) => [...container.querySelectorAll('.name-link')].map((e) => e.textContent);

describe('the Prompts list', () => {
	it('sorts by layer, the most general first, then by order', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(names(container)).toHaveLength(4));
		expect(names(container)).toEqual(['a-base', 'm-arch', 'z-crew', 'legacy-one']);
	});

	it('names the archetype and role in the Layer column and shows (no file) for a legacy module', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(names(container)).toHaveLength(4));
		expect(screen.getByText('Crew archetype panel, role coordinator')).toBeTruthy();
		expect(screen.getByText('(no file)')).toBeTruthy();
	});

	it('filters by layer and remembers the choice', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(names(container)).toHaveLength(4));
		await fireEvent.change(screen.getByLabelText('Layer'), { target: { value: 'crew' } });
		expect(names(container)).toEqual(['z-crew', 'legacy-one']);
		expect(localStorage.getItem('kubemoot-dashboard-choice-prompt-layer')).toBe('"crew"');
	});

	it('opens on the remembered layer', async () => {
		localStorage.setItem('kubemoot-dashboard-choice-prompt-layer', '"base"');
		const { container } = render(Page);
		await waitFor(() => expect(names(container)).toEqual(['a-base']));
	});

	it('says which layer has none', async () => {
		localStorage.setItem('kubemoot-dashboard-choice-prompt-layer', '"agent"');
		render(Page);
		await waitFor(() => expect(document.querySelector('.status-msg')?.textContent).toBe('No prompt modules found in the agent layer in any namespace.'));
	});

	it('clamps the description to two lines in its own block and prefers the frontmatter description', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.desc')).toHaveLength(4));
		expect([...container.querySelectorAll('.desc')].map((e) => e.textContent)).toContain('First line one');
		expect(container.querySelector('td.desc')).toBeNull();
	});
});

describe('the description of a module that has none of its own', () => {
	it('says a JSON file is a schema instead of showing its opening brace', async () => {
		vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ items: [module('s', 'base', { file: 's.schema.json', use: 'schema', content: '{\n"type":"object"}' })] }), { status: 200 })));
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.desc')?.textContent).toBe('A JSON schema the runtime checks an answer against'));
	});
});
