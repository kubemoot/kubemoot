// @vitest-environment node
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ listAgents: vi.fn(), readAgentPrompt: vi.fn(), guardNamespace: vi.fn() }));
vi.mock('#lib/server/k8s/index.js', () => ({ listAgents: mocks.listAgents }));
vi.mock('#lib/server/agent-prompt.js', () => ({ readAgentPrompt: mocks.readAgentPrompt }));
vi.mock('#lib/server/scope.js', () => ({ guardNamespace: mocks.guardNamespace }));

const { GET } = await import('./+server.js');
const call = (query: string) => GET({ url: new URL(`https://dash.test/api/kubemoot/prompt-received${query}`) } as Parameters<typeof GET>[0]);
const agent = (name: string, crew: string) => ({ metadata: { name, labels: { 'kubemoot.ai/crew': crew } } });
const layers = (module: string) => ({ layers: { sources: [{ file: 'a.md', layer: 'base', module, use: 'system' }], problem: null } });

beforeEach(() => {
	for (const m of Object.values(mocks)) m.mockReset();
	mocks.guardNamespace.mockResolvedValue(null);
	mocks.listAgents.mockResolvedValue({ items: [agent('a', 'one'), agent('b', 'two')] });
});

describe('GET /api/kubemoot/prompt-received', () => {
	it('answers the pairs the agents of the chosen crew receive, reading only that crew', async () => {
		mocks.readAgentPrompt.mockResolvedValue(layers('base-a'));
		const body = await (await call('?namespace=m&crew=one')).json();
		expect(mocks.readAgentPrompt).toHaveBeenCalledTimes(1);
		expect(body).toEqual({ agents: 1, unreadable: 0, received: [{ module: 'base-a', layer: 'base' }] });
	});

	it('counts the agents whose ConfigMap cannot be read and joins the rest', async () => {
		mocks.readAgentPrompt.mockResolvedValueOnce(layers('base-a')).mockRejectedValueOnce(new Error('forbidden'));
		const body = await (await call('?namespace=m')).json();
		expect(body).toMatchObject({ agents: 2, unreadable: 1 });
		expect(body.received).toHaveLength(1);
	});

	it('refuses a missing namespace and a namespace outside the scope, reading nothing', async () => {
		expect((await call('')).status).toBe(400);
		mocks.guardNamespace.mockResolvedValue(new Response('{}', { status: 404 }));
		expect((await call('?namespace=x')).status).toBe(404);
		expect(mocks.listAgents).not.toHaveBeenCalled();
	});
});
