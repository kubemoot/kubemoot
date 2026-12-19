import { render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { setPageUrl } from '../../../vitest-mocks/app-state.svelte.js';
import Page from './+page.svelte';

const GITHUB = 'https://github.com/example/fetch';

const report = (name: string, serverName?: string) => ({
	apiVersion: 'kubemoot.ai/v1alpha1',
	kind: 'MCPServerReport',
	metadata: { name, namespace: 'team-a' },
	spec: serverName ? { serverName, githubUrl: GITHUB } : {},
	status: { verdict: 'use' }
});

const answer = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

beforeEach(() => setPageUrl('/mcpreports'));
afterEach(() => vi.unstubAllGlobals());

describe('the MCP reports list', () => {
	it('links each card to its detail page, in its namespace', async () => {
		vi.stubGlobal('fetch', vi.fn(async () => answer({ items: [report('fetch-report', 'fetch')] })));
		render(Page);
		const link = await screen.findByRole('link', { name: 'fetch' });
		expect(link.getAttribute('href')).toBe('/mcpreports/fetch-report?namespace=team-a');
		expect(link.classList.contains('stretched-link')).toBe(true);
		expect(link.closest('.table-row')?.classList.contains('card-stretch')).toBe(true);
	});

	it('names the report when it has no server name', async () => {
		vi.stubGlobal('fetch', vi.fn(async () => answer({ items: [report('plain')] })));
		render(Page);
		const link = await screen.findByRole('link', { name: 'plain' });
		expect(link.getAttribute('href')).toBe('/mcpreports/plain?namespace=team-a');
	});

	it('still expands the summary in place with its own button', async () => {
		vi.stubGlobal('fetch', vi.fn(async () => answer({ items: [report('plain')] })));
		render(Page);
		const toggle = await screen.findByRole('button', { name: 'Show the summary of plain' });
		expect(toggle.getAttribute('aria-expanded')).toBe('false');
		toggle.click();
		await waitFor(() => expect(toggle.getAttribute('aria-expanded')).toBe('true'));
		expect(screen.getByText('Trial History (0)')).toBeTruthy();
	});

	it('keeps the server GitHub link in the expanded summary', async () => {
		vi.stubGlobal('fetch', vi.fn(async () => answer({ items: [report('fetch-report', 'fetch')] })));
		render(Page);
		expect(document.querySelector(`a[href="${GITHUB}"]`)).toBeNull();
		(await screen.findByRole('button', { name: 'Show the summary of fetch' })).click();
		await waitFor(() => expect(document.querySelectorAll(`a[href="${GITHUB}"]`).length).toBeGreaterThan(0));
	});

	it('shows the error and no cards when the list cannot be read', async () => {
		vi.stubGlobal('fetch', vi.fn(async () => answer({ error: 'You do not have permission to see this.' }, 403)));
		render(Page);
		await waitFor(() => expect(document.body.textContent).toContain('You do not have permission'));
		expect(screen.queryByRole('link', { name: 'plain' })).toBeNull();
	});
});
