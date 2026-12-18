// @vitest-environment node
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ crdWatchResponse: vi.fn(), guardNamespaceOrAll: vi.fn() }));
vi.mock('#lib/server/k8s/watch-sse.js', async () => {
	const actual = await vi.importActual<typeof import('#lib/server/k8s/watch-sse.js')>('#lib/server/k8s/watch-sse.js');
	return { ...actual, crdWatchResponse: mocks.crdWatchResponse };
});
vi.mock('#lib/server/scope.js', async () => {
	const actual = await vi.importActual<typeof import('#lib/server/scope.js')>('#lib/server/scope.js');
	return { ...actual, guardNamespaceOrAll: mocks.guardNamespaceOrAll };
});

const { GET } = await import('./+server.js');

const call = (plural: string, query = '') => GET({ params: { plural }, url: new URL(`https://dash.test/api/kubemoot/watch/${plural}${query}`) } as Parameters<typeof GET>[0]);

beforeEach(() => {
	for (const m of Object.values(mocks)) m.mockReset();
	mocks.guardNamespaceOrAll.mockResolvedValue(null);
	mocks.crdWatchResponse.mockReturnValue(new Response('ok'));
});

describe('GET /api/kubemoot/watch/{plural}', () => {
	it.each(['crewarchetypes', 'mootarchetypes', 'busaccesses'])('watches the cluster-scoped %s with no namespace and no namespace filter', async (plural) => {
		await call(plural, '?namespace=pilot');
		expect(mocks.crdWatchResponse).toHaveBeenCalledWith([plural], '');
		expect(mocks.guardNamespaceOrAll).not.toHaveBeenCalled();
	});

	it.each(['skills', 'recruitments', 'notificationsinks', 'crewschedulingpolicies', 'rerankmodels'])('watches %s in the namespace asked for, through the scope guard', async (plural) => {
		await call(plural, '?namespace=pilot');
		expect(mocks.guardNamespaceOrAll).toHaveBeenCalled();
		expect(mocks.crdWatchResponse).toHaveBeenCalledWith([plural], 'pilot', expect.any(Function));
	});

	it('answers 404 for a plural that is not a Kubemoot kind', async () => {
		expect((await call('secrets')).status).toBe(404);
		expect(mocks.crdWatchResponse).not.toHaveBeenCalled();
	});

	it('returns the guard response when the namespace is out of scope', async () => {
		mocks.guardNamespaceOrAll.mockResolvedValue(new Response('no', { status: 404 }));
		expect((await call('skills', '?namespace=other')).status).toBe(404);
		expect(mocks.crdWatchResponse).not.toHaveBeenCalled();
	});
});
