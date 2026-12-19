import { render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { page, setPageData, setPageUrl } from '../../../../vitest-mocks/app-state.svelte.js';
import Page from './+page.svelte';

const report = {
	apiVersion: 'kubemoot.ai/v1alpha1',
	kind: 'MCPServerReport',
	metadata: { name: 'fetch-report', namespace: 'team-a' },
	spec: { serverName: 'fetch', registryType: 'npm' },
	status: { verdict: 'caution', successRate: '80%', successCount: 4, failureCount: 1 }
};

const answer = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

beforeEach(() => {
	setPageData({});
	setPageUrl('/mcpreports/fetch-report?namespace=team-a');
	page.params = { name: 'fetch-report' };
	vi.stubGlobal('EventSource', class { addEventListener() {} close() {} });
});
afterEach(() => vi.unstubAllGlobals());

describe('the MCP report page', () => {
	it('shows the verdict, the counts and the views of the report it found', async () => {
		const fetchMock = vi.fn(async () => answer(report));
		vi.stubGlobal('fetch', fetchMock);
		render(Page);
		expect(await screen.findByText('caution')).toBeTruthy();
		expect(screen.getByText('80%')).toBeTruthy();
		expect(screen.getByText('4 / 1')).toBeTruthy();
		expect(screen.getByRole('combobox', { name: 'View' })).toBeTruthy();
		expect(String((fetchMock.mock.calls[0] as unknown[])[0])).toContain('/api/kubemoot/mcpserverreports/fetch-report?namespace=team-a');
	});

	it('says the report was not found', async () => {
		vi.stubGlobal('fetch', vi.fn(async () => answer({ error: 'mcpserverreports "fetch-report" not found' }, 404)));
		render(Page);
		await waitFor(() => expect(document.body.textContent).toContain('not found'));
		expect(screen.queryByRole('combobox', { name: 'View' })).toBeNull();
	});

	it('says why when the request itself fails', async () => {
		vi.stubGlobal('fetch', vi.fn(async () => { throw new Error('network down'); }));
		render(Page);
		await waitFor(() => expect(document.body.textContent).toContain('network down'));
		expect(screen.queryByRole('combobox', { name: 'View' })).toBeNull();
	});
});
