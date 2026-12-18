// @vitest-environment node
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ listKind: vi.fn(), getKind: vi.fn(), guardNamespace: vi.fn(), scopeList: vi.fn() }));
vi.mock('#lib/server/k8s/kubemoot-crds.js', async () => {
	const actual = await vi.importActual<typeof import('#lib/server/k8s/kubemoot-crds.js')>('#lib/server/k8s/kubemoot-crds.js');
	return { ...actual, listKind: mocks.listKind, getKind: mocks.getKind };
});
vi.mock('#lib/server/scope.js', async () => {
	const actual = await vi.importActual<typeof import('#lib/server/scope.js')>('#lib/server/scope.js');
	return { ...actual, guardNamespace: mocks.guardNamespace, scopeList: mocks.scopeList };
});

import { getHandler, listHandler } from './kind-routes.js';

const url = (path: string) => new URL(`https://dash.test${path}`);

beforeEach(() => {
	for (const m of Object.values(mocks)) m.mockReset();
	mocks.guardNamespace.mockResolvedValue(null);
	mocks.scopeList.mockImplementation(async (ns: string, list: (ns: string) => Promise<unknown>) => list(ns));
});

describe('listHandler for a namespaced kind', () => {
	it('lists through the scope helper, with the kind scope of the plural', async () => {
		mocks.listKind.mockResolvedValue({ items: [{ metadata: { name: 's' } }] });
		const res = await listHandler('skills')({ url: url('/api/kubemoot/skills?namespace=pilot') });
		expect(await res.json()).toEqual({ items: [{ metadata: { name: 's' } }] });
		expect(mocks.listKind).toHaveBeenCalledWith('skills', 'pilot');
		expect(mocks.scopeList).toHaveBeenCalledWith('pilot', expect.any(Function), 'namespaced');
	});

	it('lists every namespace when none is named, and treats the embedding models as shared infrastructure', async () => {
		mocks.listKind.mockResolvedValue({ items: [] });
		await listHandler('embeddingmodels')({ url: url('/api/kubemoot/embeddingmodels') });
		expect(mocks.scopeList).toHaveBeenCalledWith('', expect.any(Function), 'infra');
	});

	it('answers a refusal in words with its status', async () => {
		mocks.scopeList.mockRejectedValue(Object.assign(new Error('forbidden'), { code: 403 }));
		const res = await listHandler('skills')({ url: url('/api/kubemoot/skills') });
		expect(res.status).toBe(403);
	});
});

describe('listHandler for a cluster-scoped kind', () => {
	it('lists with no namespace and skips the namespace scope', async () => {
		mocks.listKind.mockResolvedValue({ items: [{ metadata: { name: 'panel' } }] });
		const res = await listHandler('crewarchetypes')({ url: url('/api/kubemoot/crewarchetypes?namespace=ignored') });
		expect((await res.json()).items).toHaveLength(1);
		expect(mocks.listKind).toHaveBeenCalledWith('crewarchetypes', '');
		expect(mocks.scopeList).not.toHaveBeenCalled();
	});
});

describe('getHandler', () => {
	it('reads one object after the namespace guard', async () => {
		mocks.getKind.mockResolvedValue({ metadata: { name: 'x' } });
		const res = await getHandler('recruitments')({ url: url('/api/kubemoot/recruitments/x?namespace=pilot'), params: { name: 'x' } });
		expect(await res.json()).toEqual({ metadata: { name: 'x' } });
		expect(mocks.guardNamespace).toHaveBeenCalledWith('pilot', 'namespaced');
		expect(mocks.getKind).toHaveBeenCalledWith('recruitments', 'pilot', 'x');
	});

	it('reads nothing for a namespace outside the dashboard scope', async () => {
		mocks.guardNamespace.mockResolvedValue(Response.json({ error: 'not found' }, { status: 404 }));
		const res = await getHandler('skills')({ url: url('/api/kubemoot/skills/x?namespace=other'), params: { name: 'x' } });
		expect(res.status).toBe(404);
		expect(mocks.getKind).not.toHaveBeenCalled();
	});

	it('needs no namespace for a cluster-scoped kind', async () => {
		mocks.getKind.mockResolvedValue({ metadata: { name: 'panel' } });
		const res = await getHandler('mootarchetypes')({ url: url('/api/kubemoot/mootarchetypes/commons'), params: { name: 'commons' } });
		expect(res.status).toBe(200);
		expect(mocks.guardNamespace).not.toHaveBeenCalled();
	});

	it('refuses a missing name', async () => {
		const res = await getHandler('skills')({ url: url('/api/kubemoot/skills/'), params: {} });
		expect(res.status).toBe(400);
		expect(mocks.getKind).not.toHaveBeenCalled();
	});

	it('answers a missing object with the Kubernetes status', async () => {
		mocks.getKind.mockRejectedValue(Object.assign(new Error('not found'), { code: 404 }));
		const res = await getHandler('busaccesses')({ url: url('/api/kubemoot/busaccesses/x'), params: { name: 'x' } });
		expect(res.status).toBe(404);
	});
});

describe('a cluster-scoped kind is guarded by the caller\'s own Kubernetes rights', () => {
	it('passes a 403 on the list of bus accesses through as a refusal, with the words a person reads', async () => {
		mocks.listKind.mockRejectedValue(Object.assign(new Error('busaccesses.kubemoot.ai is forbidden'), { code: 403 }));
		const res = await listHandler('busaccesses')({ url: url('/api/kubemoot/busaccesses') });
		expect(res.status).toBe(403);
		expect(JSON.stringify(await res.json())).toContain('permission');
	});

	it('passes a 403 on one bus access through as a refusal and a 401 as a sign-in that ended', async () => {
		mocks.getKind.mockRejectedValue(Object.assign(new Error('forbidden'), { code: 403 }));
		const denied = await getHandler('busaccesses')({ url: url('/api/kubemoot/busaccesses/x'), params: { name: 'x' } });
		expect(denied.status).toBe(403);
		mocks.getKind.mockRejectedValue(Object.assign(new Error('unauthorized'), { code: 401 }));
		const out = await getHandler('busaccesses')({ url: url('/api/kubemoot/busaccesses/x'), params: { name: 'x' } });
		expect(out.status).toBe(401);
	});
});
