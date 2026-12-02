// What the dashboard reads of a crew's stores (memory, workspace results, fitness artifacts)
// it reads through the crew's door, the discussion gateway, as the signed-in person. The
// dashboard's own NATS credential is the observer of the cluster account: it sees the live feed
// and nothing stored, so no code here opens a stream, a KV bucket or an object store.

import { callGateway, notSignedIn, refusal, relayRefusal } from './gateway.js';

/** The routes of a crew's door the dashboard reads stored data from. */
export const doorPath = {
	memory: (crew: string): string => `/api/v1/discussions/${encodeURIComponent(crew)}/memory`,
	/** The caller's own person-scope facts, from every crew of the Moot. */
	personMemory: '/api/v1/memory/person/export',
	workspace: (crew: string, key: string): string => `/api/v1/discussions/${encodeURIComponent(crew)}/workspace?key=${encodeURIComponent(key)}`,
	fitnessArtifact: (crew: string, key: string): string =>
		`/api/v1/discussions/${encodeURIComponent(crew)}/fitness-artifact?key=${encodeURIComponent(key)}`
};

/** The answer for a view that only a crew's door can serve now: nothing is read from NATS for it. */
export function doorOnly(what: string): Response {
	return refusal(501, `${what} is available through the crew's door only.`, { throughTheDoorOnly: true });
}

/** What a read through the door found: the bytes, nothing there, or the response to send instead. */
export type DoorRead = { kind: 'found'; bytes: Uint8Array } | { kind: 'absent' } | { kind: 'refused'; response: Response };

/**
 * Reads one stored object through the crew's door with the caller's token. A 404 is "absent"
 * (the door answers it alike for an object that is not there and one that is not the caller's);
 * any other refusal comes back as the dashboard's own response with the door's status.
 */
export async function readThroughDoor(namespace: string, crew: string, path: string): Promise<DoorRead> {
	try {
		const upstream = await callGateway(namespace, crew, path);
		if (!upstream) return { kind: 'refused', response: notSignedIn() };
		if (upstream.status === 404) return { kind: 'absent' };
		if (!upstream.ok) return { kind: 'refused', response: await relayRefusal(upstream) };
		return { kind: 'found', bytes: new Uint8Array(await upstream.arrayBuffer()) };
	} catch {
		return { kind: 'refused', response: refusal(502, "The crew's gateway could not be reached.") };
	}
}

/** A stored JSON object through the door: parsed, null when absent, or the response to send. */
export async function readJsonThroughDoor(namespace: string, crew: string, path: string): Promise<{ value: unknown } | Response> {
	const read = await readThroughDoor(namespace, crew, path);
	if (read.kind === 'refused') return read.response;
	if (read.kind === 'absent') return { value: null };
	try {
		return { value: JSON.parse(new TextDecoder().decode(read.bytes)) };
	} catch {
		return refusal(502, "The crew's gateway sent something that is not JSON.");
	}
}
