import { get } from 'svelte/store';
import { describe, expect, it, vi } from 'vitest';
import { connectionLost, watchConnection } from './connection.js';

function fakeWindow(behaviour: () => Promise<Response>) {
	return { fetch: vi.fn(behaviour) as unknown as typeof fetch, location: { origin: 'http://localhost' } };
}
const ok = () => Promise.resolve({ ok: true, status: 200 } as Response);
const refused = (): Promise<Response> => Promise.reject(new TypeError('Failed to fetch'));

describe('watchConnection', () => {
	it('marks the connection lost on a network failure and clears it on any answer', async () => {
		connectionLost.set(null);
		let next = refused;
		const win = fakeWindow(() => next());
		const undo = watchConnection(win);
		await expect(win.fetch('/api/kubemoot/crews?namespace=a')).rejects.toThrow('Failed to fetch');
		expect(get(connectionLost)).toEqual({ method: 'GET', path: '/api/kubemoot/crews?namespace=a', message: 'Failed to fetch' });
		next = () => Promise.resolve({ ok: false, status: 500 } as Response);
		await win.fetch('/api/version');
		expect(get(connectionLost)).toBeNull();
		undo();
	});

	it('ignores other failures and other servers', async () => {
		connectionLost.set(null);
		const win = fakeWindow((): Promise<Response> => Promise.reject(new Error('boom')));
		watchConnection(win);
		await expect(win.fetch('/api/x')).rejects.toThrow('boom');
		expect(get(connectionLost)).toBeNull();
		const other = fakeWindow(refused);
		watchConnection(other);
		await expect(other.fetch('https://example.com/x')).rejects.toThrow();
		expect(get(connectionLost)).toBeNull();
		await expect(other.fetch('http://localhost/api/y', { method: 'POST' })).rejects.toThrow();
		expect(get(connectionLost)?.method).toBe('POST');
	});

	it('restores fetch', () => {
		const win = fakeWindow(ok);
		const original = win.fetch;
		const undo = watchConnection(win);
		expect(win.fetch).not.toBe(original);
		undo();
		expect(win.fetch).toBe(original);
	});
});
