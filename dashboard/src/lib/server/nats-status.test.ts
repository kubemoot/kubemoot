/* eslint-disable sonarjs/no-clear-text-protocols -- fixtures: the NATS monitoring port is an in-cluster plain HTTP endpoint */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ getNatsConnection: vi.fn() }));
vi.mock('./nats-client.js', () => ({ getNatsConnection: mocks.getNatsConnection }));

import { STORES_THROUGH_THE_DOOR, monitorUrl, readNatsStatus } from './nats-status';

describe('monitorUrl', () => {
	it('prefers the setting', () => expect(monitorUrl('nats://n:4222', 'http://m:9/varz')).toBe('http://m:9/varz'));
	it('derives the monitoring port from the NATS host', () => {
		expect(monitorUrl('nats://nats.nats.svc.cluster.local:4222', undefined)).toBe('http://nats.nats.svc.cluster.local:8222/varz');
		expect(monitorUrl('nats://a:4222,nats://b:4222', undefined)).toBe('http://a:8222/varz');
	});
	it('is null without a usable address', () => {
		expect(monitorUrl(undefined, undefined)).toBeNull();
		expect(monitorUrl('not a url', undefined)).toBeNull();
	});
});

describe('readNatsStatus', () => {
	beforeEach(() => {
		vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 500 })));
	});
	afterEach(() => vi.unstubAllGlobals());

	it('reads the server from the connection and never opens JetStream', async () => {
		const jetstream = vi.fn();
		const jetstreamManager = vi.fn();
		mocks.getNatsConnection.mockResolvedValue({ info: { version: '2.12.0', server_name: 'nats-0' }, jetstream, jetstreamManager });
		const status = await readNatsStatus();
		expect(status).toMatchObject({
			connected: true,
			server: { version: '2.12.0', name: 'nats-0', uptime: null, connections: null },
			stores: [],
			absent: [],
			throughTheDoor: STORES_THROUGH_THE_DOOR
		});
		expect(jetstream).not.toHaveBeenCalled();
		expect(jetstreamManager).not.toHaveBeenCalled();
	});

	it('adds uptime and connections when the monitoring port answers', async () => {
		vi.stubGlobal('fetch', vi.fn(async () => Response.json({ uptime: '3d', connections: 12 })));
		vi.stubEnv('NATS_URL', 'nats://nats:4222');
		mocks.getNatsConnection.mockResolvedValue({ info: { version: '2.12.0', server_name: 'n' } });
		expect((await readNatsStatus()).server).toMatchObject({ uptime: '3d', connections: 12 });
		vi.unstubAllEnvs();
	});

	it('says plainly that NATS is not reachable, with the reason', async () => {
		mocks.getNatsConnection.mockRejectedValue(new Error('connection refused'));
		expect(await readNatsStatus()).toMatchObject({ connected: false, error: 'connection refused', stores: [], absent: [] });
	});

	it('names the stores and limits as available through the door only', () => {
		expect(STORES_THROUGH_THE_DOOR).toContain("crew's door only");
	});
});
