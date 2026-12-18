import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { connectionLost } from '#lib/stores/connection.js';
import { resetComponentVersions } from '#lib/system-info.js';
import { setPageUrl } from '../../../../vitest-mocks/app-state.svelte';
import ErrorReport from './ErrorReport.svelte';
import ConnectionBanner from '../layout/ConnectionBanner.svelte';

const writeText = vi.fn();

beforeEach(() => {
	resetComponentVersions();
	writeText.mockReset();
	connectionLost.set(null);
	setPageUrl('/dashboard/crews?secret=1');
	Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
	vi.stubGlobal(
		'fetch',
		vi.fn(async (url: string) => ({
			ok: true,
			json: async () => (String(url).includes('system-info') ? { release: '1.0.0', operatorVersion: '1.0.0', operatorImage: 'op:1', operatorStartedAt: '' } : { version: '2.0.0' })
		}))
	);
});

describe('ErrorReport', () => {
	it('shows the message and the two buttons', () => {
		render(ErrorReport, { message: 'Could not list crews' });
		expect(screen.getByText('Could not list crews')).toBeTruthy();
		expect(screen.getByRole('button', { name: 'Copy report' })).toBeTruthy();
		const link = screen.getByRole<HTMLAnchorElement>('link', { name: 'Open an issue' });
		expect(link.href).toContain('https://github.com/kubemoot/kubemoot/issues/new?title=Dashboard%20error%3A%20Could%20not%20list%20crews');
		expect(link.target).toBe('_blank');
	});

	it('copies a report with the call, the status and the versions, without query values', async () => {
		writeText.mockResolvedValue(undefined);
		render(ErrorReport, { message: 'forbidden', status: 403, method: 'GET', path: '/api/kubemoot/crews?namespace=team-a' });
		await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
		await new Promise((r) => setTimeout(r));
		await fireEvent.click(screen.getByRole('button', { name: 'Copy report' }));
		const text = writeText.mock.calls[0][0] as string;
		expect(text).toContain('Attempted: GET /api/kubemoot/crews\n');
		expect(text).toContain('Status:    403');
		expect(text).toContain('Dashboard: v2.0.0');
		expect(text).toContain('Page:      /dashboard/crews\n');
		expect(text).not.toContain('team-a');
		expect(text).not.toContain('secret');
		await waitFor(() => expect(screen.getByRole('button', { name: 'Report copied' })).toBeTruthy());
	});

	it('shows the report in a text box to copy by hand when the clipboard refuses', async () => {
		writeText.mockRejectedValue(new Error('denied'));
		render(ErrorReport, { message: 'boom', status: 500 });
		await fireEvent.click(screen.getByRole('button', { name: 'Copy report' }));
		const box = await screen.findByLabelText<HTMLTextAreaElement>('Error report to copy');
		expect(box.value).toContain('Error:     boom');
	});

	it('leaves the buttons to the banner while the connection is lost', () => {
		connectionLost.set({ method: 'GET', path: '/api/x', message: 'Failed to fetch' });
		render(ErrorReport, { message: 'Failed to fetch' });
		expect(screen.getByText('Failed to fetch')).toBeTruthy();
		expect(screen.queryByRole('button', { name: 'Copy report' })).toBeNull();
	});
});

describe('ConnectionBanner', () => {
	it('appears on a lost connection with the copy button and clears when a fetch succeeds', async () => {
		render(ConnectionBanner);
		expect(screen.queryByRole('alert')).toBeNull();
		connectionLost.set({ method: 'GET', path: '/api/kubemoot/crews', message: 'Failed to fetch' });
		await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('Connection to the dashboard server lost'));
		expect(screen.getByRole('button', { name: 'Copy report' })).toBeTruthy();
		connectionLost.set(null);
		await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
	});
});
