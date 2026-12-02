// The NATS status the dashboard can read as the user "observer" of the cluster account: whether
// the server answers, its version and name, and the monitoring port when it is reachable. The
// observer holds no JetStream grant, so streams, buckets, object stores and the account's limits
// are not read here; the status says they are available through a crew's door only.
import type { NatsConnection } from 'nats';
import { getNatsConnection } from './nats-client.js';
import type { NatsServerInfo, NatsStatus } from '#lib/nats/status.js';

/** How long the server waits for NATS before the page shows it as not reachable. */
const CONNECT_TIMEOUT_MS = 4000;

function withTimeout<T>(work: Promise<T>, ms: number, what: string): Promise<T> {
	let timer: ReturnType<typeof setTimeout>;
	const timeout = new Promise<never>((_, reject) => {
		timer = setTimeout(() => reject(new Error(`${what} timed out after ${ms} ms`)), ms);
	});
	return Promise.race([work, timeout]).finally(() => clearTimeout(timer));
}

/** Server version and name from the connection; uptime and connections from the monitoring port when it answers. */
async function serverInfo(nc: NatsConnection): Promise<NatsServerInfo> {
	const info = nc.info;
	const monitor = await monitoringVarz();
	return {
		version: info?.version ?? 'unknown',
		name: info?.server_name ?? '',
		uptime: monitor?.uptime ?? null,
		connections: monitor?.connections ?? null
	};
}

/** The monitoring endpoint is optional: NATS_MONITOR_URL, else port 8222 of the server's host. */
export function monitorUrl(natsUrl: string | undefined, override: string | undefined): string | null {
	if (override) return override;
	if (!natsUrl) return null;
	try {
		const url = new URL(natsUrl.split(',')[0]);
		return `http://${url.hostname}:8222/varz`;
	} catch {
		return null;
	}
}

async function monitoringVarz(): Promise<{ uptime: string; connections: number } | null> {
	const url = monitorUrl(process.env.NATS_URL, process.env.NATS_MONITOR_URL);
	if (!url) return null;
	try {
		const res = await fetch(url, { signal: AbortSignal.timeout(1500) });
		if (!res.ok) return null;
		const varz = (await res.json()) as { uptime?: string; connections?: number };
		return typeof varz.uptime === 'string' && typeof varz.connections === 'number'
			? { uptime: varz.uptime, connections: varz.connections }
			: null;
	} catch {
		return null;
	}
}

function disconnected(error: unknown): NatsStatus {
	return {
		connected: false,
		error: error instanceof Error ? error.message : 'NATS is not reachable',
		checkedAt: new Date().toISOString(),
		stores: [],
		absent: []
	};
}

/** What the dashboard says in place of the stores and the account limits it cannot read. */
export const STORES_THROUGH_THE_DOOR = "Streams, buckets and storage limits are not read by the dashboard. They are available through the crew's door only.";

/** The server as the observer sees it, or a disconnected status when NATS cannot be reached. */
export async function readNatsStatus(): Promise<NatsStatus> {
	try {
		const nc = await withTimeout(getNatsConnection(), CONNECT_TIMEOUT_MS, 'NATS connection');
		return {
			connected: true,
			checkedAt: new Date().toISOString(),
			server: await serverInfo(nc),
			stores: [],
			absent: [],
			throughTheDoor: STORES_THROUGH_THE_DOOR
		};
	} catch (e) {
		return disconnected(e);
	}
}
