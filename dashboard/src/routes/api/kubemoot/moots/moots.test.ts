// @vitest-environment node
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ listMoots: vi.fn(), scopeItems: vi.fn() }));
vi.mock('#lib/server/k8s/index.js', async () => {
	const errors = await vi.importActual<typeof import('#lib/server/k8s/errors.js')>('#lib/server/k8s/errors.js');
	return { kubeFailure: errors.kubeFailure, listMoots: mocks.listMoots };
});
vi.mock('#lib/server/scope.js', () => ({ scopeItems: mocks.scopeItems }));

const { GET } = await import('./+server.js');

beforeEach(() => {
	for (const m of Object.values(mocks)) m.mockReset();
	mocks.scopeItems.mockImplementation(async (items: unknown[]) => items);
});

describe('GET /api/kubemoot/moots', () => {
	it('lists the Moots the person may see, never cached, limited by the namespace each owns', async () => {
		const moots = [{ metadata: { name: 'a' }, status: { namespace: 'pilot', archetype: 'commons' } }];
		mocks.listMoots.mockResolvedValue(moots);
		const res = await GET({} as Parameters<typeof GET>[0]);
		expect(await res.json()).toEqual({ items: moots });
		expect(res.headers.get('Cache-Control')).toBe('no-store');
		const namespaceOf = mocks.scopeItems.mock.calls[0][1] as (m: unknown) => string;
		expect(namespaceOf(moots[0])).toBe('pilot');
		expect(namespaceOf({ metadata: { name: 'b' } })).toBe('');
	});

	it('answers a refusal in words', async () => {
		mocks.listMoots.mockRejectedValue(Object.assign(new Error('forbidden'), { code: 403 }));
		expect((await GET({} as Parameters<typeof GET>[0])).status).toBe(403);
	});
});
