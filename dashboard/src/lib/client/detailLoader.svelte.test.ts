import { afterEach, describe, expect, it, vi } from 'vitest';
import { DetailLoader } from './detailLoader.svelte.js';

afterEach(() => vi.unstubAllGlobals());

const answer = (body: unknown, status = 200) => vi.fn(async () => new Response(JSON.stringify(body), { status }));

describe('DetailLoader', () => {
	it('loads the resource and stops loading', async () => {
		vi.stubGlobal('fetch', answer({ metadata: { name: 'x' } }));
		const d = new DetailLoader<{ metadata: { name: string } }>('skill');
		expect(d.loading).toBe(true);
		await d.load('/api/x');
		expect(d.resource?.metadata.name).toBe('x');
		expect(d.loading).toBe(false);
		expect(d.error).toBeNull();
	});

	it('says what the server said when the first load fails', async () => {
		vi.stubGlobal('fetch', answer({ error: 'You do not have permission' }, 403));
		const d = new DetailLoader('skill');
		await d.load('/api/x');
		expect(d.error).toBe('You do not have permission');
		expect(d.resource).toBeNull();
	});

	it('says the kind was not found when the answer has no reason', async () => {
		vi.stubGlobal('fetch', answer({}, 404));
		const d = new DetailLoader('skill');
		await d.load('/api/x');
		expect(d.error).toBe('The skill was not found');
	});

	it('keeps what is on screen when a refresh fails, and shows no loading mark for it', async () => {
		vi.stubGlobal('fetch', answer({ metadata: { name: 'x' } }));
		const d = new DetailLoader<{ metadata: { name: string } }>('skill');
		await d.load('/api/x');
		vi.stubGlobal('fetch', vi.fn(async () => Promise.reject(new Error('network'))));
		const refresh = d.load('/api/x');
		expect(d.loading).toBe(false);
		await refresh;
		expect(d.error).toBeNull();
		expect(d.resource?.metadata.name).toBe('x');
	});

	it('reports a network failure on the first load', async () => {
		vi.stubGlobal('fetch', vi.fn(async () => Promise.reject(new Error('network down'))));
		const d = new DetailLoader('skill');
		await d.load('/api/x');
		expect(d.error).toBe('network down');
	});
});
