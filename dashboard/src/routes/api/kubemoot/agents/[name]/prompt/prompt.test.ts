// @vitest-environment node
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ readAgentPrompt: vi.fn(), guardNamespace: vi.fn() }));
vi.mock('#lib/server/agent-prompt.js', () => ({ readAgentPrompt: mocks.readAgentPrompt }));
vi.mock('#lib/server/scope.js', () => ({ guardNamespace: mocks.guardNamespace }));

const { GET } = await import('./+server.js');

const call = (name: string, query = '?namespace=pilot') => GET({ params: { name }, url: new URL(`https://dash.test/api/kubemoot/agents/${name}/prompt${query}`) } as Parameters<typeof GET>[0]);

beforeEach(() => {
	for (const m of Object.values(mocks)) m.mockReset();
	mocks.guardNamespace.mockResolvedValue(null);
});

describe('GET /api/kubemoot/agents/{name}/prompt', () => {
	it('answers the prompt with its parsed layers', async () => {
		mocks.readAgentPrompt.mockResolvedValue({ configMapName: 'meta-policy', layers: { sources: [], problem: null } });
		const res = await call('meta');
		expect(mocks.readAgentPrompt).toHaveBeenCalledWith('pilot', 'meta', false);
		expect((await res.json()).layers).toEqual({ sources: [], problem: null });
	});

	it('answers only the layers for ?fields=layers', async () => {
		mocks.readAgentPrompt.mockResolvedValue({ configMapName: 'meta-policy', layers: null });
		await call('meta', '?namespace=pilot&fields=layers');
		expect(mocks.readAgentPrompt).toHaveBeenCalledWith('pilot', 'meta', true);
	});

	it('answers 404 with the ConfigMap name when it cannot be read', async () => {
		mocks.readAgentPrompt.mockRejectedValue(new Error('configmaps "meta-policy" not found'));
		const res = await call('meta');
		expect(res.status).toBe(404);
		expect(await res.json()).toMatchObject({ configMapName: 'meta-policy', namespace: 'pilot' });
	});

	it('refuses a name that is not a Kubernetes name and a namespace outside the scope, reading nothing', async () => {
		expect((await call('../x')).status).toBe(400);
		mocks.guardNamespace.mockResolvedValue(new Response('{"error":"nf"}', { status: 404 }));
		expect((await call('meta', '?namespace=other')).status).toBe(404);
		expect(mocks.readAgentPrompt).not.toHaveBeenCalled();
	});
});
