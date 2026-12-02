// @vitest-environment node
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ list: vi.fn() }));
vi.mock('#lib/server/k8s/index.js', () => ({ listMCPServerReports: mocks.list }));
vi.mock('#lib/server/scope.js', () => ({ scopeList: async (ns: string, list: (n: string) => Promise<unknown>) => list(ns) }));

import { GET } from './+server';

type Call = (event: unknown) => Promise<Response>;
const get = (query: string) => (GET as unknown as Call)({ url: new URL(`http://localhost/api/kubemoot/mcpserverreports${query}`) });

beforeEach(() => {
	mocks.list.mockReset();
	mocks.list.mockResolvedValue({ items: [] });
});

describe('GET /api/kubemoot/mcpserverreports', () => {
	it('lists across namespaces when none is asked for', async () => {
		await get('');
		expect(mocks.list).toHaveBeenCalledWith('');
	});

	it('lists the one namespace asked for', async () => {
		await get('?namespace=team-a');
		expect(mocks.list).toHaveBeenCalledWith('team-a');
	});
});
