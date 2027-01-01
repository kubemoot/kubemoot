import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { page, setPageUrl } from '../../../../vitest-mocks/app-state.svelte.js';
import Page from './+page.svelte';

const agent = {
	apiVersion: 'kubemoot.ai/v1alpha1',
	kind: 'Agent',
	metadata: { name: 'meta', namespace: 'crew-a', annotations: { 'kubemoot.ai/scale-to-zero': 'true' } },
	spec: { type: 'specialist' },
	status: { phase: 'Running', ready: true, endpoint: 'meta.crew-a.svc:8080' }
};

const json = (body: unknown, ok = true) => Promise.resolve({ ok, json: async () => body });
const NEVER = new Promise<never>(() => undefined);

let answers: Record<string, () => Promise<unknown>>;

beforeEach(() => {
	setPageUrl('/agents/meta?namespace=crew-a');
	page.params = { name: 'meta' };
	answers = {
		'/api/kubemoot/agents/meta?': () => json(agent),
		'/api/kubemoot/agents/meta/replicas': () => json({ desired: 1, ready: 1 }),
		'/api/kubemoot/agents/meta/prompt': () => json({ systemPrompt: 'be brief', configMapName: 'meta-policy' }),
		'/api/nats/kv': () => json({ agents: {} })
	};
	vi.stubGlobal(
		'fetch',
		vi.fn((url: string) => {
			const hit = Object.entries(answers).find(([path]) => String(url).includes(path));
			return hit ? hit[1]() : json({ items: [] });
		})
	);
});

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe('the agent page', () => {
	it('shows the agent while the bus read has not answered, and never waits for it', async () => {
		answers['/api/nats/kv'] = () => NEVER;
		render(Page);
		await waitFor(() => expect(screen.getByText('Ready')).toBeTruthy());
		expect(screen.queryByText('Loading...')).toBeNull();
	});

	it('says how many instances run from the Deployment, not from the Agent status', async () => {
		render(Page);
		await waitFor(() => expect(screen.getByText('1/1')).toBeTruthy());
	});

	it('shows 0/0 for an idle scale-to-zero agent rather than 0 of 1', async () => {
		answers['/api/kubemoot/agents/meta/replicas'] = () => json({ desired: 0, ready: 0 });
		render(Page);
		await waitFor(() => expect(screen.getByText('0/0')).toBeTruthy());
		expect(screen.queryByText('0/1')).toBeNull();
	});

	it('shows no count when the Deployment cannot be read', async () => {
		answers['/api/kubemoot/agents/meta/replicas'] = () => json({ error: 'nope' }, false);
		render(Page);
		await waitFor(() => expect(screen.getByText('Replicas')).toBeTruthy());
		expect(screen.queryByText(/^\d+\/\d+$/)).toBeNull();
	});

	it('asks for the agent once, not once on mount and again from the refresh effect', async () => {
		render(Page);
		await waitFor(() => expect(screen.getByText('Replicas')).toBeTruthy());
		const agentCalls = (fetch as ReturnType<typeof vi.fn>).mock.calls.filter(([u]) => /agents\/meta\?namespace/.test(String(u)));
		expect(agentCalls.length).toBe(1);
	});
});

const LAYERS = {
	'careful-worker.md': { layer: 'base', module: 'kubemoot-base-careful-worker-md', use: 'system' },
	'recheck.md': { layer: 'crew', module: 'my-recheck', use: 'turn' },
	'ratify.md': { layer: 'crew-archetype', module: 'panel-ratify-coord', use: 'turn', role: 'coordinator' },
	'answer.schema.json': { layer: 'base', module: 'kubemoot-base-answer', use: 'schema' }
};

const layeredPrompt = (over: Record<string, unknown> = {}) => ({
	configMapName: 'meta-policy',
	namespace: 'crew-a',
	operatorNamespace: 'kubemoot',
	systemPrompt: 'Say when you do not know.\n\nBe brief.',
	keys: [],
	data: { 'recheck.md': '[RECHECK] other words', 'ratify.md': 'coordinator ratify', 'answer.schema.json': '{"type":"object"}' },
	layers: {
		sources: Object.entries(LAYERS)
			.map(([file, s]) => ({ file, ...s }))
			.sort((a, b) => a.file.localeCompare(b.file)),
		problem: null
	},
	modules: [
		{ module: 'kubemoot-base-careful-worker-md', namespace: 'kubemoot', file: 'careful-worker.md', layer: 'base', use: 'system', order: 10, content: '---\nname: careful\ndescription: "Work carefully"\n---\n# Careful\n\nSay when you do not know.' },
		{ module: 'kubemoot-base-recheck-md', namespace: 'kubemoot', file: 'recheck.md', layer: 'base', use: 'turn', order: 100 },
		{ module: 'my-recheck', namespace: 'crew-a', file: 'recheck.md', layer: 'crew', use: 'turn', order: 100, content: '[RECHECK] other words' },
		{ module: 'panel-ratify-coord', namespace: 'kubemoot', file: 'ratify.md', layer: 'crew-archetype', role: 'coordinator', use: 'turn', order: 100, content: 'coordinator ratify' },
		{ module: 'kubemoot-base-answer', namespace: 'kubemoot', file: 'answer.schema.json', layer: 'base', use: 'schema', order: 100, content: '{"type":"object"}' }
	],
	modulesProblem: null,
	...over
});

/** Picks a view of the prompt (As sent is the default). */
async function chooseView(id: 'sent' | 'layer' | 'assembled') {
	await fireEvent.change(await screen.findByLabelText('Prompt view'), { target: { value: id } });
}

describe('the prompt views of the agent page', () => {
	it('offers the three views, opens on As sent, and opens its system group first', async () => {
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt());
		const { container } = render(Page);
		const select = await screen.findByLabelText<HTMLSelectElement>('Prompt view');
		expect([...select.options].map((o) => o.textContent)).toEqual(['As sent', 'By layer', 'Assembled system prompt']);
		expect(select.value).toBe('sent');
		await waitFor(() => expect(container.querySelectorAll('details.sent-group')).toHaveLength(3));
		const titles = [...container.querySelectorAll('.sent-group > summary')].map((e) => e.firstChild?.textContent?.trim());
		expect(titles).toEqual(['Every call: the system prompt', 'One per turn: the runtime uses the file for the kind of turn it builds', 'With an answer (schema)']);
		const open = [...container.querySelectorAll<HTMLDetailsElement>('details.sent-group')].map((d) => d.open);
		expect(open).toEqual([true, false, false]);
		expect(container.querySelector('.totals')?.textContent).toMatch(/^A call carries about \d+/);
		// This fixture's operator records no positions, so the system files are not numbered.
		expect(container.querySelector('.sent-group .number')).toBeNull();
		expect(container.querySelector('.order-note')?.textContent).toBe('Order unknown: this operator does not record positions.');
	});

	it('numbers a system file by the position the operator recorded, when the files make the assembled prompt', async () => {
		const sources = [{ file: 'careful-worker.md', layer: 'base', module: 'kubemoot-base-careful-worker-md', use: 'system', position: 1 }];
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt({ layers: { sources, problem: null }, systemPrompt: '# Careful\n\nSay when you do not know.' }));
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.sent-group .number')?.textContent).toBe('1.'));
		expect(container.querySelector('.order-note')).toBeNull();
	});

	it('drops the numbers and says the order is unverified when the files do not make the assembled prompt', async () => {
		const sources = [{ file: 'careful-worker.md', layer: 'base', module: 'kubemoot-base-careful-worker-md', use: 'system', position: 1 }];
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt({ layers: { sources, problem: null }, systemPrompt: 'something else' }));
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.order-note')?.textContent).toMatch(/^The order is unverified/));
		expect(container.querySelector('.sent-group .number')).toBeNull();
	});

	it('shows a token estimate on every file and group, and remembers the chosen view', async () => {
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt());
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('details.sent-group')).toHaveLength(3));
		expect([...container.querySelectorAll('.file .tokens')].every((e) => /^about [\d,]+ tokens$/.test(e.textContent ?? ''))).toBe(true);
		expect(container.querySelectorAll('.group-title .tokens')).toHaveLength(3);
		await chooseView('layer');
		expect(localStorage.getItem('kubemoot-dashboard-choice-prompt-view')).toBe('"layer"');
	});

	it('filters by use in the As sent view and the By layer view, and the name filter works in both', async () => {
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt());
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('details.sent-group')).toHaveLength(3));
		const use = screen.getByLabelText('Use');
		await fireEvent.change(use, { target: { value: 'turn' } });
		expect([...container.querySelectorAll('.sent-group .file-name')].map((e) => e.textContent).sort((a, b) => a.localeCompare(b))).toEqual(['ratify.md', 'recheck.md']);
		await chooseView('layer');
		expect([...container.querySelectorAll('.file-name')].map((e) => e.textContent).sort((a, b) => a.localeCompare(b))).toEqual(['ratify.md', 'recheck.md']);
		await fireEvent.change(use, { target: { value: 'all' } });
		await fireEvent.input(screen.getByLabelText('Filter files by name'), { target: { value: 'SCHEMA' } });
		expect([...container.querySelectorAll('.file-name')].map((e) => e.textContent)).toEqual(['answer.schema.json']);
		await chooseView('sent');
		expect([...container.querySelectorAll('.file-name')].map((e) => e.textContent)).toEqual(['answer.schema.json']);
	});
});

describe('the prompt of the agent page', () => {
	it('groups the files by layer, the layer that wins first, each file marked with its use and its module', async () => {
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt());
		const { container } = render(Page);
		await chooseView('layer');
		await waitFor(() => expect(container.querySelectorAll('.group')).toHaveLength(3));
		const layerOrder = [...container.querySelectorAll('.group-title')].map((e) => e.firstChild?.textContent?.trim());
		expect(layerOrder).toEqual(['Crew', 'Crew archetype, role coordinator', 'Base']);
		const base = container.querySelectorAll('.group')[2];
		expect([...base.querySelectorAll('.file-name')].map((e) => e.textContent)).toEqual(['careful-worker.md', 'answer.schema.json']);
		const uses = [...container.querySelectorAll('.file .use')].map((e) => e.textContent);
		expect(uses).toEqual(expect.arrayContaining(['system', 'turn', 'schema']));
	});

	it('says which file of a lower layer a file replaced', async () => {
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt());
		const { container } = render(Page);
		await waitFor(() => expect(container.textContent).toContain('Replaced kubemoot-base-recheck-md of the Base layer'));
	});

	it('renders the markdown of a file and links its module', async () => {
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt());
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.file .markdown h1')?.textContent).toBe('Careful'));
		const link = screen.getByRole('link', { name: 'kubemoot-base-careful-worker-md' });
		expect(link.getAttribute('href')).toBe('/promptmodules/kubemoot-base-careful-worker-md?namespace=kubemoot');
	});

	it('does not say no promptRefs are declared for an agent whose prompt comes from layers', async () => {
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt());
		render(Page);
		await waitFor(() => expect(screen.getByText('Say when you do not know.', { exact: false })).toBeTruthy());
		expect(document.body.textContent).not.toContain('No promptRefs declared');
	});

	it('keeps the assembled system prompt reachable as another view', async () => {
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt());
		const { container } = render(Page);
		await chooseView('assembled');
		expect(container.querySelector('pre.system-text')?.textContent).toBe('Say when you do not know.\n\nBe brief.');
		await chooseView('layer');
		expect(container.querySelector('pre.system-text')).toBeNull();
	});

	it('shows what it can of a layers.json that is malformed, and says so', async () => {
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt({ layers: { sources: [], problem: 'layers.json is not valid JSON.' } }));
		render(Page);
		await screen.findByText('layers.json is not valid JSON.');
		expect(document.body.textContent).toContain('records no prompt files');
	});

	it('shows an older answer that has only the system prompt, without failing', async () => {
		render(Page);
		await waitFor(() => expect(document.body.textContent).toContain('records no prompt files'));
	});

	it('names the ConfigMap when the prompt cannot be read', async () => {
		answers['/api/kubemoot/agents/meta/prompt'] = () => json({ error: 'not found', configMapName: 'meta-policy' }, false);
		render(Page);
		await screen.findByText(/not readable: not found/);
		expect(screen.getByText('meta-policy')).toBeTruthy();
	});

	it('still lists the promptRefs an agent declares', async () => {
		answers['/api/kubemoot/agents/meta?'] = () => json({ ...agent, spec: { type: 'specialist', prompt: { promptRefs: ['pilot-voice'] } } });
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt());
		render(Page);
		const chip = await screen.findByRole('link', { name: 'pilot-voice' });
		expect(chip.getAttribute('href')).toBe('/promptmodules/pilot-voice?namespace=crew-a');
	});

	it('opens every layer but the base, which stays folded with its count', async () => {
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt());
		const { container } = render(Page);
		await chooseView('layer');
		await waitFor(() => expect(container.querySelectorAll('details.group')).toHaveLength(3));
		const open = [...container.querySelectorAll<HTMLDetailsElement>('details.group')].map((d) => [d.querySelector('.group-title')?.firstChild?.textContent?.trim(), d.open]);
		expect(open).toEqual([['Crew', true], ['Crew archetype, role coordinator', true], ['Base', false]]);
		expect(container.querySelectorAll('details.group')[2].querySelector('.count')?.textContent).toBe('2');
	});

	it('says in one line what the prompt is made of', async () => {
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt());
		const { container } = render(Page);
		await chooseView('layer');
		await waitFor(() => expect(container.querySelector('.summary')?.textContent).toBe('4 files: 2 base, 1 crew archetype (coordinator), 1 crew, 1 replaced'));
	});

	it('marks a file that replaced another with the module it replaced', async () => {
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt());
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.replaces')?.textContent).toBe('replaces kubemoot-base-recheck-md'));
	});

	it('keeps only the replaced files when asked, and remembers the choice', async () => {
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt());
		const { container } = render(Page);
		const box = await screen.findByLabelText<HTMLInputElement>('Replaced only');
		await fireEvent.click(box);
		expect([...container.querySelectorAll('.file-name')].map((e) => e.textContent)).toEqual(['recheck.md']);
		expect(localStorage.getItem('kubemoot-dashboard-choice-prompt-replaced-only')).toBe('true');
	});

	it('filters the files by name and says when none matches', async () => {
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt());
		const { container } = render(Page);
		const input = await screen.findByLabelText<HTMLInputElement>('Filter files by name');
		await fireEvent.input(input, { target: { value: 'SCHEMA' } });
		expect([...container.querySelectorAll('.file-name')].map((e) => e.textContent)).toEqual(['answer.schema.json']);
		await fireEvent.input(input, { target: { value: 'zzz' } });
		expect(screen.getByText('No file matches the filter.')).toBeTruthy();
	});

	it('shows why an agent is not ready under its title, and the status above the prompt', async () => {
		answers['/api/kubemoot/agents/meta?'] = () => json({ ...agent, status: { phase: 'Unschedulable', ready: false, message: 'no model meets the requirements of phase=mulling' } });
		answers['/api/kubemoot/agents/meta/prompt'] = () => json(layeredPrompt());
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.not-ready-reason')?.textContent).toBe('no model meets the requirements of phase=mulling'));
		const titles = [...container.querySelectorAll('h3.title')].map((e) => e.textContent?.trim() ?? '');
		const status = titles.findIndex((t) => t === 'Status');
		const prompt = titles.findIndex((t) => t.startsWith('Prompt'));
		expect(status).toBeGreaterThanOrEqual(0);
		expect(status).toBeLessThan(prompt);
	});

	it('shows no reason for a ready agent', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(screen.getByText('Ready')).toBeTruthy());
		expect(container.querySelector('.not-ready-reason')).toBeNull();
	});
});
