import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { describe, expect, it, vi } from 'vitest';
import MemoryImport from './MemoryImport.svelte';

const scope = { namespace: 'pilot', crew: 'homelab-pilot' };
const counts = { accepted: 2, merged: 0, replaced: 0, refused: 1, tombstones: 0 };
const results = [{ identifier: 'bad', status: 'refused', reason: 'credential: the text holds a credential' }];
const answer = (dryRun: boolean) => ({ ok: true, status: 200, json: async () => ({ dryRun, counts, results }) });

async function choose(file: File) {
	const input = screen.getByLabelText<HTMLInputElement>(/Choose an OMPI export/);
	await fireEvent.change(input, { target: { files: [file] } });
}

describe('MemoryImport', () => {
	it('reads a chosen file as a dry run first and shows the counts and the reasons, writing nothing', async () => {
		const fetchFn = vi.fn().mockResolvedValue(answer(true));
		render(MemoryImport, { scope, endpoint: '/api/import', fetchFn });
		await choose(new File(['zip'], 'memory.zip'));
		await waitFor(() => expect(screen.getByRole('status').textContent).toContain('2 facts would be added'));
		expect(fetchFn).toHaveBeenCalledTimes(1);
		expect(fetchFn.mock.calls[0][0]).toBe('/api/import?namespace=pilot&crew=homelab-pilot&dryRun=true');
		expect(screen.getByText(/credential: the text holds a credential/)).toBeTruthy();
	});

	it('imports for real only after the person confirms, and tells the page', async () => {
		const fetchFn = vi.fn().mockResolvedValueOnce(answer(true)).mockResolvedValueOnce(answer(false));
		const onimported = vi.fn();
		render(MemoryImport, { scope, endpoint: '/api/import', fetchFn, onimported });
		await choose(new File(['zip'], 'memory.zip'));
		await fireEvent.click(await screen.findByRole('button', { name: 'Confirm import' }));
		await waitFor(() => expect(screen.getByRole('status').textContent).toContain('2 facts were added'));
		expect(fetchFn.mock.calls[1][0]).toContain('dryRun=false');
		expect(onimported).toHaveBeenCalledOnce();
		expect(screen.queryByRole('button', { name: 'Confirm import' })).toBeNull();
	});

	it("targets the Moot's scope and labels its button for it", async () => {
		const fetchFn = vi.fn().mockResolvedValue(answer(true));
		render(MemoryImport, { scope, endpoint: '/api/import', memoryScope: 'moot', fetchFn });
		expect(screen.getByRole('button', { name: 'Import Moot' })).toBeTruthy();
		await choose(new File(['zip'], 'memory.zip'));
		await waitFor(() => expect(fetchFn).toHaveBeenCalled());
		expect(fetchFn.mock.calls[0][0]).toBe('/api/import?namespace=pilot&crew=homelab-pilot&scope=moot&dryRun=true');
	});

	it('shows the message when the import cannot be done, and offers no confirmation', async () => {
		const fetchFn = vi.fn().mockResolvedValue({ ok: false, status: 400, json: async () => ({ error: 'not an OMPI export' }) });
		render(MemoryImport, { scope, endpoint: '/api/import', fetchFn });
		await choose(new File(['x'], 'a.zip'));
		await waitFor(() => expect(screen.getByRole('alert').textContent).toBe('not an OMPI export'));
		expect(screen.queryByRole('button', { name: 'Confirm import' })).toBeNull();
	});

	it('offers no confirmation when nothing would change', async () => {
		const none = { ok: true, status: 200, json: async () => ({ dryRun: true, counts: { ...counts, accepted: 0 }, results: [] }) };
		render(MemoryImport, { scope, endpoint: '/api/import', fetchFn: vi.fn().mockResolvedValue(none) });
		await choose(new File(['x'], 'a.zip'));
		await waitFor(() => expect(screen.getByRole('status')).toBeTruthy());
		expect(screen.queryByRole('button', { name: 'Confirm import' })).toBeNull();
	});
});
