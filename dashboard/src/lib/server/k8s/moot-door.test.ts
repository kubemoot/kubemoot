// @vitest-environment node
/* eslint-disable sonarjs/no-clear-text-protocols -- fixtures: the Moot publishes its in-cluster door as a plain http address, which the dashboard raises to https */
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ moot: vi.fn() }));
vi.mock('./client.js', () => ({
	getCustomObjectsApi: () => ({ getNamespacedCustomObject: (ref: unknown) => mocks.moot(ref) })
}));

import { MootDoorDenied, getMootDoorAddress } from './moot-door';

beforeEach(() => {
	mocks.moot.mockReset();
});

describe('getMootDoorAddress', () => {
	it('reads the address from the status of the namespace Moot, named moot', async () => {
		mocks.moot.mockResolvedValue({ status: { doorAddress: 'http://moot-door.ns.svc.cluster.local' } });
		expect(await getMootDoorAddress('ns')).toBe('http://moot-door.ns.svc.cluster.local');
		expect(mocks.moot).toHaveBeenCalledWith({ group: 'kubemoot.ai', version: 'v1alpha1', namespace: 'ns', plural: 'moots', name: 'moot' });
	});

	it('is an error, never a fallback to a gateway of the crew, for a Moot that is not there yet', async () => {
		mocks.moot.mockRejectedValue({ code: 404 });
		await expect(getMootDoorAddress('ns')).rejects.toThrow('has no Moot yet');
	});

	it('still serves a Moot that is being deleted, which holds until its crews are gone', async () => {
		mocks.moot.mockResolvedValue({ metadata: { deletionTimestamp: '2026-12-01T00:00:00Z' }, status: { doorAddress: 'http://moot-door.ns.svc' } });
		expect(await getMootDoorAddress('ns')).toBe('http://moot-door.ns.svc');
	});

	it('is an error for a Moot whose door has no address yet', async () => {
		mocks.moot.mockResolvedValue({ status: {} });
		await expect(getMootDoorAddress('ns')).rejects.toThrow('no door address yet');
		mocks.moot.mockResolvedValue({});
		await expect(getMootDoorAddress('ns')).rejects.toThrow('no door address yet');
	});

	it.each([500, undefined])('is an error, never "no Moot", when the read fails with %s', async (code) => {
		mocks.moot.mockRejectedValue(code === undefined ? new Error('network') : { code });
		await expect(getMootDoorAddress('ns')).rejects.toThrow('could not be read');
	});
});

describe('a refused read of the Moot', () => {
	it.each([401, 403])('is MootDoorDenied for %s, which says what to ask for', async (code) => {
		mocks.moot.mockRejectedValue({ code });
		const err = await getMootDoorAddress('team-a').catch((e: unknown) => e);
		expect(err).toBeInstanceOf(MootDoorDenied);
		expect((err as Error).message).toContain('team-a');
		expect((err as Error).message).toContain('get the Moot');
	});
});
