import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ readNatsStatus: vi.fn() }));
vi.mock('#lib/server/nats-status.js', () => ({ readNatsStatus: mocks.readNatsStatus }));
vi.mock('#lib/server/k8s/client.js', () => ({ getCoreApi: () => ({}) }));

type Call = () => Promise<Response>;

describe('NATS status routes', () => {
	beforeEach(() => {
		vi.resetModules();
		mocks.readNatsStatus.mockReset();
	});

	it('GET /api/nats/status answers what the read returns, uncached by the browser', async () => {
		mocks.readNatsStatus.mockResolvedValue({ connected: true, stores: [], absent: [], checkedAt: 'now' });
		const { GET } = await import('./status/+server');
		const res = await (GET as unknown as Call)();
		expect(res.headers.get('Cache-Control')).toBe('no-store');
		expect(await res.json()).toMatchObject({ connected: true });
	});

	it('shares one read between requests inside the interval', async () => {
		mocks.readNatsStatus.mockResolvedValue({ connected: true, stores: [], absent: [], checkedAt: 'now' });
		const { GET } = await import('./status/+server');
		await (GET as unknown as Call)();
		await (GET as unknown as Call)();
		expect(mocks.readNatsStatus).toHaveBeenCalledTimes(1);
	});

	it.each([
		['crews', './crews/+server', "A crew's storage use"],
		['kv', './kv/+server', 'Agent heartbeats'],
		['history', './history/+server', 'Stored discussion history'],
		['stream', './stream/+server', 'Replaying the discussion stream']
	])('GET /api/nats/%s answers that it is available through the crew\'s door only, and opens no NATS', async (_name, path, what) => {
		const { GET } = await import(/* @vite-ignore */ path);
		const res = await (GET as unknown as Call)();
		expect(res.status).toBe(501);
		expect(await res.json()).toEqual({ error: `${what} is available through the crew's door only.`, throughTheDoorOnly: true });
	});
});
