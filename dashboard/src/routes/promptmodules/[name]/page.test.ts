import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { page, setPageUrl } from '../../../../vitest-mocks/app-state.svelte.js';
import Page from './+page.svelte';

const module = (over: Record<string, unknown> = {}, labels: Record<string, string> = {}) => ({
	apiVersion: 'kubemoot.ai/v1alpha1',
	kind: 'PromptModule',
	metadata: { name: 'my-recheck', namespace: 'pilot', labels: { 'kubemoot.ai/layer': 'crew', ...labels } },
	spec: { file: 'recheck.md', use: 'turn', order: 100, content: '---\nname: recheck\nuse: turn\n---\n\n# Recheck\n\nAsk again <script>x</script>.', ...over },
	status: { ready: true }
});

const agent = (name: string, namespace = 'pilot', promptRefs: string[] = []) => ({ metadata: { name, namespace }, spec: { prompt: { promptRefs } } });
const layers = (...modules: [string, string][]) => ({ layers: { sources: modules.map(([layer, mod]) => ({ file: 'recheck.md', layer, module: mod, use: 'turn' })), problem: null } });

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

let routes: Record<string, () => Response>;

beforeEach(() => {
	setPageUrl('/promptmodules/my-recheck?namespace=pilot');
	page.params = { name: 'my-recheck' };
	routes = {
		'/api/kubemoot/promptmodules/my-recheck': () => json(module()),
		'/api/kubemoot/agents': () => json({ items: [agent('a'), agent('b', 'pilot', ['my-recheck']), agent('c')] }),
		'/api/kubemoot/agents/a/prompt': () => json(layers(['crew', 'my-recheck'])),
		'/api/kubemoot/agents/b/prompt': () => json(layers(['crew', 'my-recheck'])),
		'/api/kubemoot/agents/c/prompt': () => json(layers(['crew', 'other']))
	};
	vi.stubGlobal(
		'fetch',
		vi.fn(async (url: string) => {
			const hit = routes[String(url).split('?')[0]];
			return hit ? hit() : json({ items: [] });
		})
	);
});
afterEach(() => vi.unstubAllGlobals());

describe('the PromptModule page', () => {
	it('shows the file, use, layer, archetype, role and agent of the module', async () => {
		routes['/api/kubemoot/promptmodules/my-recheck'] = () => json(module({}, { 'kubemoot.ai/layer': 'crew-archetype', 'kubemoot.ai/archetype': 'panel', 'kubemoot.ai/role': 'coordinator', 'kubemoot.ai/agent': 'meta' }));
		const { container } = render(Page);
		await screen.findByText('recheck.md');
		const rows = Object.fromEntries([...container.querySelectorAll('.refs-table tr')].map((tr) => [tr.querySelector('th')?.textContent, tr.querySelector('td')?.textContent]));
		expect(rows).toMatchObject({ File: 'recheck.md', Use: 'turn', Layer: 'Crew archetype', Archetype: 'panel', Role: 'coordinator', Agent: 'meta', Ready: 'Yes' });
	});

	it('renders the markdown without its frontmatter, with raw HTML as text, and has no ADL Content heading', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.markdown h1')?.textContent).toBe('Recheck'));
		expect(container.querySelector('.markdown script')).toBeNull();
		expect(container.querySelector('.markdown')?.textContent).toContain('<script>x</script>');
		expect(container.textContent).not.toContain('name: recheck');
		expect(screen.queryByText('ADL Content')).toBeNull();
		expect(screen.getByText('Content')).toBeTruthy();
	});

	it('shows the source as written, frontmatter included, from the other view', async () => {
		const { container } = render(Page);
		await screen.findByRole('button', { name: 'Source' });
		await fireEvent.click(screen.getByRole('button', { name: 'Source' }));
		expect(container.querySelector('pre.adl-content')?.textContent).toContain('name: recheck');
	});

	it('counts the agents that list it in promptRefs and those whose layers name it, once each', async () => {
		render(Page);
		await screen.findByRole('link', { name: 'b' });
		const names = screen.getAllByRole('link').map((l) => l.textContent).filter((t) => ['a', 'b', 'c'].includes(t ?? ''));
		expect(names).toEqual(['a', 'b']);
		expect(screen.getByText('Referenced By (2)')).toBeTruthy();
		expect(screen.getByText('spec.promptRefs and Crew')).toBeTruthy();
		// The Layer row of the file table and the Through cell of agent a.
		expect(screen.getAllByText('Crew', { selector: 'td' })).toHaveLength(2);
	});

	it('does not count an agent whose layers name the module in another layer', async () => {
		routes['/api/kubemoot/agents/a/prompt'] = () => json(layers(['agent', 'my-recheck']));
		render(Page);
		await screen.findByRole('link', { name: 'b' });
		expect(screen.queryByRole('link', { name: 'a' })).toBeNull();
	});

	it('looks in every namespace for a base module, which reaches every agent', async () => {
		routes['/api/kubemoot/promptmodules/my-recheck'] = () => json(module({}, { 'kubemoot.ai/layer': 'base' }));
		routes['/api/kubemoot/agents'] = () => json({ items: [agent('x', 'team-a')] });
		routes['/api/kubemoot/agents/x/prompt'] = () => json(layers(['base', 'my-recheck']));
		render(Page);
		const link = await screen.findByRole('link', { name: 'x' });
		expect(link.getAttribute('href')).toBe('/agents/x?namespace=team-a');
		const urls = (fetch as ReturnType<typeof vi.fn>).mock.calls.map(([u]) => String(u));
		expect(urls).toContain('/api/kubemoot/agents?namespace=');
		expect(urls.some((u) => u.includes('/agents/x/prompt?namespace=team-a&fields=layers'))).toBe(true);
	});

	it('falls back to the module namespace when the person may not list every namespace', async () => {
		routes['/api/kubemoot/promptmodules/my-recheck'] = () => json(module({}, { 'kubemoot.ai/layer': 'base' }));
		const agentCalls: string[] = [];
		vi.stubGlobal(
			'fetch',
			vi.fn(async (url: string) => {
				const u = String(url);
				if (u.startsWith('/api/kubemoot/agents?')) {
					agentCalls.push(u);
					return u.endsWith('namespace=') ? json({ error: 'forbidden' }, 403) : json({ items: [agent('b', 'pilot', ['my-recheck'])] });
				}
				return (routes[u.split('?')[0]] ?? (() => json({ items: [] })))();
			})
		);
		render(Page);
		await screen.findByRole('link', { name: 'b' });
		expect(agentCalls).toEqual(['/api/kubemoot/agents?namespace=', '/api/kubemoot/agents?namespace=pilot']);
	});

	it('says plainly when nobody uses it, and when the agents cannot be listed', async () => {
		routes['/api/kubemoot/agents'] = () => json({ items: [] });
		render(Page);
		expect(await screen.findByText(/No agent that you may see lists this module/)).toBeTruthy();
	});

	it('says the agents could not be listed', async () => {
		routes['/api/kubemoot/agents'] = () => json({ error: 'x' }, 500);
		render(Page);
		expect(await screen.findByText('The agents could not be listed.')).toBeTruthy();
	});

	it('shows a JSON schema as code, not markdown', async () => {
		routes['/api/kubemoot/promptmodules/my-recheck'] = () => json(module({ file: 'a.schema.json', use: 'schema', content: '{"type":"object"}' }));
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('pre.lines.file-json')?.textContent).toBe('{"type":"object"}'));
	});

	it('reads a legacy module with no file as a system file named for the module', async () => {
		routes['/api/kubemoot/promptmodules/my-recheck'] = () => json(module({ file: undefined, use: undefined, content: 'DEFINE DOMAIN x' }));
		render(Page);
		expect(await screen.findByText(/a legacy module/)).toBeTruthy();
	});

	it('reads the layers of the first 60 agents only and says that the rest were not checked', async () => {
		const many = Array.from({ length: 61 }, (_, n) => agent(`agent-${String(n).padStart(2, '0')}`));
		routes['/api/kubemoot/agents'] = () => json({ items: many });
		const read: string[] = [];
		for (const a of many) {
			routes[`/api/kubemoot/agents/${a.metadata.name}/prompt`] = () => {
				read.push(a.metadata.name);
				return json(layers(['crew', 'my-recheck']));
			};
		}
		render(Page);
		expect(await screen.findByText('Only the first 60 of 61 agents were checked for use through layers.')).toBeTruthy();
		expect(read).toHaveLength(60);
		expect(read).not.toContain('agent-60');
	});

	it('leaves out a row that has no value, so the table holds only what the module says', async () => {
		const { container } = render(Page);
		await screen.findByText('recheck.md');
		const labels = [...container.querySelectorAll('.refs-table tr th')].map((th) => th.textContent);
		expect(labels).toEqual(['File', 'Use', 'Layer', 'Ready']);
	});

	it('shows ADL as the lines it is, in the rendered view and in the source view', async () => {
		const adl = 'DEFINE DOMAIN panel-advisory\nDESCRIPTION Advice\nASSERT one thing\nNEVER another';
		routes['/api/kubemoot/promptmodules/my-recheck'] = () => json(module({ file: 'advisory.md', use: 'system', content: adl }));
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.rendered pre.lines')?.textContent).toBe(adl));
		expect(container.querySelector('.rendered .markdown')).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: 'Source' }));
		expect(container.querySelector('pre.adl-content')?.textContent).toBe(adl);
	});

	it('names the layer, archetype and role an agent gets the module through', async () => {
		routes['/api/kubemoot/promptmodules/my-recheck'] = () => json(module({}, { 'kubemoot.ai/layer': 'crew-archetype', 'kubemoot.ai/archetype': 'panel', 'kubemoot.ai/role': 'coordinator' }));
		routes['/api/kubemoot/agents/a/prompt'] = () => json({ layers: { sources: [{ file: 'recheck.md', layer: 'crew-archetype', module: 'my-recheck', use: 'turn', role: 'coordinator' }], problem: null } });
		render(Page);
		expect(await screen.findByText('Crew archetype panel, role coordinator', { selector: 'td' })).toBeTruthy();
	});
});
