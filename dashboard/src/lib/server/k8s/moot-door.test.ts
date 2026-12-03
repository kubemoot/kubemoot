// @vitest-environment node
/* eslint-disable sonarjs/no-clear-text-protocols -- fixtures: the Moot publishes its in-cluster door as a plain http address, which the dashboard raises to https */
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ list: vi.fn() }));
vi.mock('./client.js', () => ({
	getCustomObjectsApi: () => ({ listClusterCustomObject: (ref: unknown) => mocks.list(ref) })
}));

import { MootDoorDenied, getMootDoorAddress } from './moot-door';

const moot = (name: string, namespace: string, status: object = {}, metadata: object = {}) => ({ metadata: { name, ...metadata }, status: { namespace, ...status } });

beforeEach(() => {
	mocks.list.mockReset();
});

describe('getMootDoorAddress', () => {
	it('reads the address from the status of the Moot that owns the namespace, found in the reports API list', async () => {
		mocks.list.mockResolvedValue({ items: [moot('other', 'elsewhere', { doorAddress: 'http://wrong' }), moot('pilot', 'ns', { doorAddress: 'http://moot-door.ns.svc.cluster.local' })] });
		expect(await getMootDoorAddress('ns')).toBe('http://moot-door.ns.svc.cluster.local');
		expect(mocks.list).toHaveBeenCalledWith({ group: 'reports.kubemoot.ai', version: 'v1alpha1', plural: 'moots' });
	});

	it('is an error, never a fallback to a gateway of the crew, for a namespace no listed Moot owns', async () => {
		mocks.list.mockResolvedValue({ items: [moot('other', 'elsewhere', { doorAddress: 'http://x' })] });
		await expect(getMootDoorAddress('ns')).rejects.toThrow('has no Moot yet');
		mocks.list.mockResolvedValue({});
		await expect(getMootDoorAddress('ns')).rejects.toThrow('has no Moot yet');
	});

	it('does not match a Moot by its name: a Moot named like the namespace that owns another is not its door', async () => {
		mocks.list.mockResolvedValue({ items: [moot('ns', 'moot-ns', { doorAddress: 'http://wrong' })] });
		await expect(getMootDoorAddress('ns')).rejects.toThrow('has no Moot yet');
	});

	it('still serves a Moot that is being deleted, which holds until its crews are gone', async () => {
		mocks.list.mockResolvedValue({ items: [moot('pilot', 'ns', { doorAddress: 'http://moot-door.ns.svc' }, { deletionTimestamp: '2026-12-01T00:00:00Z' })] });
		expect(await getMootDoorAddress('ns')).toBe('http://moot-door.ns.svc');
	});

	it('is an error for a Moot whose door has no address yet', async () => {
		mocks.list.mockResolvedValue({ items: [moot('pilot', 'ns')] });
		await expect(getMootDoorAddress('ns')).rejects.toThrow('no door address yet');
	});

	it.each([500, undefined])('is an error, never "no Moot", when the read fails with %s', async (code) => {
		mocks.list.mockRejectedValue(code === undefined ? new Error('network') : { code });
		await expect(getMootDoorAddress('ns')).rejects.toThrow('could not be read');
	});
});

describe('a refused list of Moots', () => {
	it.each([401, 403])('is MootDoorDenied for %s, which says what to ask for', async (code) => {
		mocks.list.mockRejectedValue({ code });
		const err = await getMootDoorAddress('team-a').catch((e: unknown) => e);
		expect(err).toBeInstanceOf(MootDoorDenied);
		expect((err as Error).message).toContain('team-a');
		expect((err as Error).message).toContain('get the Moot');
	});
});
