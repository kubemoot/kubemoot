// @vitest-environment node
/* eslint-disable sonarjs/no-clear-text-protocols -- fixtures: the Moot publishes its in-cluster door as a plain http address, which the dashboard raises to https */
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ moot: vi.fn(), crew: vi.fn() }));
// The one client serves both reads: the Moot, and the crew that says whether the namespace has one.
vi.mock('./client.js', () => ({
	getCustomObjectsApi: () => ({
		getNamespacedCustomObject: (ref: { plural: string }) => (ref.plural === 'crews' ? mocks.crew(ref) : mocks.moot(ref))
	})
}));

import { MootDoorDenied, getMootDoorAddress } from './moot-door';

const crewWith = (reason?: string, status: 'True' | 'False' = 'False') => ({
	status: { conditions: reason ? [{ type: 'Moot', status, reason }] : [] }
});

beforeEach(() => {
	mocks.moot.mockReset();
	// A crew that says nothing about a Moot: the Moot decides.
	mocks.crew.mockReset().mockResolvedValue(crewWith());
});

describe('getMootDoorAddress', () => {
	it('reads the address from the status of the namespace Moot, named moot', async () => {
		mocks.moot.mockResolvedValue({ status: { doorAddress: 'http://moot-door.ns.svc.cluster.local' } });
		expect(await getMootDoorAddress('ns', 'pilot')).toBe('http://moot-door.ns.svc.cluster.local');
		expect(mocks.moot).toHaveBeenCalledWith({ group: 'kubemoot.ai', version: 'v1alpha1', namespace: 'ns', plural: 'moots', name: 'moot' });
	});

	it('does not read the Moot of a namespace the crew says has none, so no right on Moots is needed there', async () => {
		mocks.crew.mockResolvedValue(crewWith('Defaulted'));
		mocks.moot.mockRejectedValue({ code: 403 });
		expect(await getMootDoorAddress('ns', 'pilot')).toBe('');
		expect(mocks.moot).not.toHaveBeenCalled();
	});

	it('reads the Moot of a crew that says it is in one', async () => {
		mocks.crew.mockResolvedValue(crewWith('InMoot', 'True'));
		mocks.moot.mockResolvedValue({ status: { doorAddress: 'http://moot-door.ns.svc.cluster.local' } });
		expect(await getMootDoorAddress('ns', 'pilot')).toBe('http://moot-door.ns.svc.cluster.local');
	});

	it.each([{ code: 403 }, new Error('away')])('reads the Moot when the crew cannot be read (%s)', async (failure) => {
		mocks.crew.mockRejectedValue(failure);
		mocks.moot.mockResolvedValue({ status: { doorAddress: 'http://moot-door.ns.svc.cluster.local' } });
		expect(await getMootDoorAddress('ns', 'pilot')).toBe('http://moot-door.ns.svc.cluster.local');
	});

	it('is empty for a namespace whose Moot is not there, so each crew has its own gateway', async () => {
		mocks.moot.mockRejectedValue({ code: 404 });
		expect(await getMootDoorAddress('ns', 'pilot')).toBe('');
	});

	it('is empty for a Moot that is being deleted, whose crews take their own doors back', async () => {
		mocks.moot.mockResolvedValue({ metadata: { deletionTimestamp: '2026-12-01T00:00:00Z' }, status: { doorAddress: 'http://x' } });
		expect(await getMootDoorAddress('ns', 'pilot')).toBe('');
	});

	it('is an error for a Moot whose door has no address yet', async () => {
		mocks.moot.mockResolvedValue({ status: {} });
		await expect(getMootDoorAddress('ns', 'pilot')).rejects.toThrow('no door address yet');
		mocks.moot.mockResolvedValue({});
		await expect(getMootDoorAddress('ns', 'pilot')).rejects.toThrow('no door address yet');
	});

	it.each([500, undefined])('is an error, never "no Moot", when the read fails with %s', async (code) => {
		mocks.moot.mockRejectedValue(code === undefined ? new Error('network') : { code });
		await expect(getMootDoorAddress('ns', 'pilot')).rejects.toThrow('could not be read');
	});
});

describe('a refused read of a Moot the crew says exists', () => {
	it.each([401, 403])('is MootDoorDenied for %s, which says what to ask for', async (code) => {
		mocks.moot.mockRejectedValue({ code });
		const err = await getMootDoorAddress('team-a', 'pilot').catch((e: unknown) => e);
		expect(err).toBeInstanceOf(MootDoorDenied);
		expect((err as Error).message).toContain('team-a');
		expect((err as Error).message).toContain('get the Moot');
	});
});
