import { fireEvent, render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import type { PromptFileView, PromptView } from '#lib/prompt-layers.js';
import PromptFiles from './PromptFiles.svelte';

const file = (name: string, text: string): PromptFileView => ({
	file: name,
	layer: 'crew',
	label: name,
	module: 'm',
	moduleNamespace: 'ns',
	use: 'system',
	legacy: false,
	description: '',
	placeholders: [],
	marker: [],
	format: 'markdown',
	text,
	replaced: []
});

const view = (text: string): PromptView => ({
	problems: [],
	groups: [{ layer: 'crew', role: undefined, files: [file('a.md', text), file('b.md', 'other')] }]
} as unknown as PromptView);

const fileDetails = (name: string) => screen.getByText(name).closest('details') as HTMLDetailsElement;

describe('PromptFiles', () => {
	it('keeps an expanded file expanded after the object is refreshed with new data', async () => {
		const { rerender } = render(PromptFiles, { view: view('first'), systemPrompt: null, configMapName: 'cm' });
		const details = fileDetails('a.md');
		expect(details.open).toBe(false);
		details.querySelector('summary')?.click();
		await fireEvent(details, new Event('toggle'));
		expect(fileDetails('a.md').open).toBe(true);

		await rerender({ view: view('second, changed'), systemPrompt: null, configMapName: 'cm' });
		expect(fileDetails('a.md').open).toBe(true);
		expect(fileDetails('b.md').open).toBe(false);
	});

	it('keeps a collapsed group collapsed after a refresh', async () => {
		const { rerender, container } = render(PromptFiles, { view: view('first'), systemPrompt: null, configMapName: 'cm' });
		const group = container.querySelector('details.group') as HTMLDetailsElement;
		expect(group.open).toBe(true);
		group.open = false;
		await fireEvent(group, new Event('toggle'));
		await rerender({ view: view('second'), systemPrompt: null, configMapName: 'cm' });
		expect((container.querySelector('details.group') as HTMLDetailsElement).open).toBe(false);
	});
});
