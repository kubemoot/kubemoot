// @vitest-environment node
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { BearerToken } from './auth/bearer-token';
import { runWithIdentity } from './auth/identity';

vi.mock('./k8s/kubemoot-crds.js', () => ({ getCrew: vi.fn() }));
// The tests read the doors of a namespace with no Moot: a crew's own gateway.
vi.mock('./k8s/moot-door.js', async (original) => ({
	...(await original<typeof import('./k8s/moot-door.js')>()),
	getMootDoorAddress: async () => ''
}));
vi.mock('./scope.js', () => ({ guardNamespace: async () => null }));

import { doorOnly, doorPath, readJsonThroughDoor, readThroughDoor } from './crew-door';

const asCaller = <T>(fn: () => T) =>
	runWithIdentity({ kind: 'caller', username: 'u', token: new BearerToken('callers-token'), ended: new AbortController().signal }, fn);

let fetchMock: ReturnType<typeof vi.fn>;
beforeEach(() => {
	fetchMock = vi.fn();
	vi.stubGlobal('fetch', fetchMock);
});
afterEach(() => vi.unstubAllGlobals());

describe('doorPath', () => {
	it('names the memory, workspace and fitness routes of the crew, encoding the key', () => {
		expect(doorPath.memory('pilot')).toBe('/api/v1/discussions/pilot/memory');
		expect(doorPath.workspace('pilot', 'ns/pilot/t/a/1-x')).toBe('/api/v1/discussions/pilot/workspace?key=ns%2Fpilot%2Ft%2Fa%2F1-x');
		expect(doorPath.fitnessArtifact('pilot', 'ns/s/run/s0-i1.json')).toBe(
			'/api/v1/discussions/pilot/fitness-artifact?key=ns%2Fs%2Frun%2Fs0-i1.json'
		);
		expect(doorPath.memory('a/../b')).not.toContain('/../');
	});
});

describe('doorOnly', () => {
	it('says plainly that the view is available through the door only', async () => {
		const res = doorOnly('Stream history');
		expect(res.status).toBe(501);
		expect(await res.json()).toEqual({ error: "Stream history is available through the crew's door only.", throughTheDoorOnly: true });
	});
});

describe('readThroughDoor', () => {
	it('reads the bytes with the caller token', async () => {
		fetchMock.mockResolvedValue(new Response('hello'));
		const read = await asCaller(() => readThroughDoor('ns', 'pilot', '/x'));
		expect(read.kind).toBe('found');
		if (read.kind === 'found') expect(new TextDecoder().decode(read.bytes)).toBe('hello');
		expect(fetchMock.mock.calls[0][1].headers.Authorization).toBe('Bearer callers-token');
	});

	it('calls a 404 absent and relays any other refusal with its status', async () => {
		fetchMock.mockResolvedValueOnce(new Response('{}', { status: 404 }));
		expect((await asCaller(() => readThroughDoor('ns', 'pilot', '/x'))).kind).toBe('absent');
		fetchMock.mockResolvedValueOnce(new Response('{"error":"no"}', { status: 403 }));
		const refused = await asCaller(() => readThroughDoor('ns', 'pilot', '/x'));
		expect(refused.kind === 'refused' && refused.response.status).toBe(403);
	});

	it('asks nobody to sign in when no one is, and is a 502 when the door cannot be reached', async () => {
		const none = await readThroughDoor('ns', 'pilot', '/x');
		expect(none.kind === 'refused' && none.response.status).toBe(401);
		expect(fetchMock).not.toHaveBeenCalled();
		fetchMock.mockRejectedValue(new Error('down'));
		const down = await asCaller(() => readThroughDoor('ns', 'pilot', '/x'));
		expect(down.kind === 'refused' && down.response.status).toBe(502);
	});
});

describe('readJsonThroughDoor', () => {
	it('parses JSON, gives null when absent, and refuses what is not JSON', async () => {
		fetchMock.mockResolvedValueOnce(new Response('{"a":1}'));
		expect(await asCaller(() => readJsonThroughDoor('ns', 'pilot', '/x'))).toEqual({ value: { a: 1 } });
		fetchMock.mockResolvedValueOnce(new Response('', { status: 404 }));
		expect(await asCaller(() => readJsonThroughDoor('ns', 'pilot', '/x'))).toEqual({ value: null });
		fetchMock.mockResolvedValueOnce(new Response('not json'));
		const bad = await asCaller(() => readJsonThroughDoor('ns', 'pilot', '/x'));
		expect(bad instanceof Response && bad.status).toBe(502);
	});
});
