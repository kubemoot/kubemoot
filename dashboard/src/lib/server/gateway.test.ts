// @vitest-environment node
/* eslint-disable sonarjs/no-clear-text-protocols -- fixtures: the Moot publishes its in-cluster door as a plain http address, which the dashboard raises to https */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { BearerToken } from './auth/bearer-token';
import { runWithIdentity } from './auth/identity';

const mocks = vi.hoisted(() => ({ getCrew: vi.fn(), getMootDoorAddress: vi.fn(async () => '') }));
vi.mock('./k8s/kubemoot-crds.js', () => ({ getCrew: mocks.getCrew }));
vi.mock('./k8s/moot-door.js', async (original) => ({
	...(await original<typeof import('./k8s/moot-door.js')>()),
	getMootDoorAddress: mocks.getMootDoorAddress
}));
vi.mock('./scope.js', () => ({ guardNamespace: async () => null }));

import {
	accessReasonHeaders,
	callGateway,
	describeRefusal,
	doorBase,
	gateRequest,
	gatewayUrl,
	parseAsk,
	relayRefusal,
	requireCrewAccess,
	proxyGateway,
	resolveGatewayUrl
} from './gateway';
import { MootDoorDenied } from './k8s/moot-door';

const asCaller = <T>(fn: () => T) =>
	runWithIdentity({ kind: 'caller', username: 'u', token: new BearerToken('callers-token'), ended: new AbortController().signal }, fn);

let fetchMock: ReturnType<typeof vi.fn>;
beforeEach(() => {
	fetchMock = vi.fn(async () => new Response('{}', { status: 200 }));
	vi.stubGlobal('fetch', fetchMock);
	mocks.getCrew.mockReset().mockResolvedValue({});
	mocks.getMootDoorAddress.mockReset().mockResolvedValue('');
});
afterEach(() => vi.unstubAllGlobals());

describe('gatewayUrl', () => {
	it('addresses the crew Service in its namespace', () => {
		expect(gatewayUrl('team-a', 'pilot', '/api/v1/discussions/pilot', '')).toBe(
			'https://pilot-discussion.team-a.svc.cluster.local/api/v1/discussions/pilot'
		);
	});

	it('fills a template', () => {
		expect(gatewayUrl('ns', 'c', '/x', 'http://localhost:8080/{namespace}/{crew}/')).toBe('http://localhost:8080/ns/c/x');
	});

	it.each(['', 'A', 'a.b', 'a/b', '-a', 'a b', 'x@evil.test', 'a'.repeat(64)])('refuses the name %j', (name) => {
		expect(() => gatewayUrl(name, 'c', '/x', '')).toThrow();
		expect(() => gatewayUrl('ns', name, '/x', '')).toThrow();
	});
});

describe('doorBase', () => {
	it('is the in-cluster Service the Moot names, over https, which is how the dashboard reaches gateways by default', () => {
		expect(doorBase('http://moot-door.ns.svc.cluster.local', 'ns', '')).toBe('https://moot-door.ns.svc.cluster.local');
		expect(doorBase('http://moot-door.ns.svc.cluster.local/', 'ns', 'https://x/{crew}')).toBe('https://moot-door.ns.svc.cluster.local');
		expect(doorBase('https://front.ns.svc:8443/x?y#z', 'ns', '')).toBe('https://front.ns.svc');
	});

	it('speaks http when the install says its gateways are plain http', () => {
		expect(doorBase('http://moot-door.ns.svc.cluster.local', 'ns', 'http://{crew}-discussion.{namespace}.svc')).toBe(
			'http://moot-door.ns.svc.cluster.local'
		);
	});

	it('does not follow the address of a shared Gateway route: the namespace door Service is reached', () => {
		expect(doorBase('https://gw.example.org/api/v1/namespaces/ns/', 'ns', '')).toBe('https://moot-door.ns.svc');
	});

	it.each([
		'https://evil.example.org',
		'http://moot-door.other.svc.cluster.local',
		'http://moot-door.ns.svc.example.org',
		'https://user:pass@moot-door.ns.svc',
		'file:///etc/passwd',
		'ftp://moot-door.ns.svc',
		'moot-door',
		''
	])('never sends a token to %j: the namespace door Service is reached instead', (address) => {
		expect(doorBase(address, 'ns', '')).toBe('https://moot-door.ns.svc');
	});
});

describe('resolveGatewayUrl', () => {
	const path = '/api/v1/discussions/pilot';

	it('goes to the Moot door at the Service the Moot publishes, naming the crew in the path', async () => {
		const door = vi.fn(async () => 'http://moot-door.team-a.svc.cluster.local');
		expect(await resolveGatewayUrl('team-a', 'pilot', path, '', door)).toBe(
			'https://moot-door.team-a.svc.cluster.local/api/v1/discussions/pilot'
		);
		expect(door).toHaveBeenCalledWith('team-a', 'pilot');
	});

	it('uses the door for every crew of the namespace, never a name built from the crew', async () => {
		const door = async () => 'http://moot-door.team-a.svc.cluster.local';
		const one = await resolveGatewayUrl('team-a', 'one', '/api/v1/discussions/one', '', door);
		const two = await resolveGatewayUrl('team-a', 'two', '/api/v1/discussions/two', '', door);
		expect(new URL(one).host).toBe(new URL(two).host);
		expect(one).not.toContain('-discussion');
	});

	it('keeps the crew gateway when the namespace has no Moot', async () => {
		expect(await resolveGatewayUrl('team-a', 'pilot', path, '', async () => '')).toBe(
			'https://pilot-discussion.team-a.svc.cluster.local/api/v1/discussions/pilot'
		);
		expect(await resolveGatewayUrl('ns', 'c', '/x', 'http://localhost:8080/{namespace}/{crew}/', async () => '')).toBe(
			'http://localhost:8080/ns/c/x'
		);
	});

	it('is an error, not a fallback, when the Moot cannot be read', async () => {
		const failing = async () => {
			throw new Error('api away');
		};
		await expect(resolveGatewayUrl('ns', 'c', '/x', '', failing)).rejects.toThrow('api away');
	});

	it('refuses an invalid name before it reads the cluster', async () => {
		const door = vi.fn(async () => '');
		await expect(resolveGatewayUrl('NS', 'c', '/x', '', door)).rejects.toThrow();
		await expect(resolveGatewayUrl('ns', 'a/b', '/x', '', door)).rejects.toThrow();
		expect(door).not.toHaveBeenCalled();
	});
});

describe('proxyGateway with a Moot', () => {
	const ok = () => new Response('done');

	it('answers 403, in words that say what to ask for, when the person may not read the Moot', async () => {
		mocks.getMootDoorAddress.mockRejectedValue(new MootDoorDenied('team-a'));
		const res = await asCaller(() => proxyGateway('team-a', 'pilot', '/x', {}, ok));
		expect(res.status).toBe(403);
		expect(JSON.stringify(await res.json())).toContain('get the Moot');
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it('answers 502 when the Moot cannot be read for any other reason', async () => {
		mocks.getMootDoorAddress.mockRejectedValue(new Error('api away'));
		const res = await asCaller(() => proxyGateway('team-a', 'pilot', '/x', {}, ok));
		expect(res.status).toBe(502);
	});

	it('relays the answer of the door like the answer of a crew gateway', async () => {
		mocks.getMootDoorAddress.mockResolvedValue('http://moot-door.team-a.svc.cluster.local');
		const res = await asCaller(() => proxyGateway('team-a', 'pilot', '/x', {}, ok));
		expect(await res.text()).toBe('done');
		expect(fetchMock.mock.calls[0][0]).toBe('https://moot-door.team-a.svc.cluster.local/x');
	});
});

describe('callGateway', () => {
	it('calls the Moot door, with the caller token, when the namespace has a Moot', async () => {
		mocks.getMootDoorAddress.mockResolvedValue('http://moot-door.ns.svc.cluster.local');
		await asCaller(() => callGateway('ns', 'pilot', '/api/v1/discussions/pilot', { method: 'POST', body: { message: 'hi' } }));
		const [url, init] = fetchMock.mock.calls[0];
		expect(url).toBe('https://moot-door.ns.svc.cluster.local/api/v1/discussions/pilot');
		expect(init.headers.Authorization).toBe('Bearer callers-token');
	});

	it('does not read the Moot when nobody is signed in', async () => {
		await callGateway('ns', 'pilot', '/x');
		expect(mocks.getMootDoorAddress).not.toHaveBeenCalled();
	});

	it('fails without a call when the Moot cannot be read', async () => {
		mocks.getMootDoorAddress.mockRejectedValue(new Error('no door address yet'));
		await expect(asCaller(() => callGateway('ns', 'pilot', '/x'))).rejects.toThrow('no door address yet');
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it('sends the signed-in caller bearer token, exactly as kmctl does', async () => {
		await asCaller(() => callGateway('ns', 'pilot', '/api/v1/discussions/pilot', { method: 'POST', body: { message: 'hi' } }));
		const [url, init] = fetchMock.mock.calls[0];
		expect(url).toContain('pilot-discussion.ns.svc');
		expect(init.method).toBe('POST');
		expect(init.headers.Authorization).toBe('Bearer callers-token');
		expect(init.redirect).toBe('manual');
		expect(JSON.parse(init.body)).toEqual({ message: 'hi' });
	});

	it('sends nothing when nobody is signed in', async () => {
		expect(await callGateway('ns', 'pilot', '/x')).toBeNull();
		expect(await runWithIdentity({ kind: 'anonymous' }, () => callGateway('ns', 'pilot', '/x'))).toBeNull();
		expect(fetchMock).not.toHaveBeenCalled();
	});
});

describe('the gateway refusals', () => {
	const refusal = (status: number, error?: string) => new Response(JSON.stringify(error ? { error } : {}), { status });

	it.each([
		[401, /did not accept your token/],
		[403, /do not have permission/],
		[404, /not yours/],
		[503, /right now/]
	])('say %i plainly and keep the status', async (status, words) => {
		const res = await relayRefusal(refusal(status));
		expect(res.status).toBe(status);
		expect((await res.json()).error).toMatch(words);
	});

	it('adds the gateway reason', async () => {
		expect(await describeRefusal(refusal(403, 'caller may not get crews'))).toContain('caller may not get crews');
	});

	it('copes with a body that is not JSON', async () => {
		expect(await describeRefusal(new Response('<html>', { status: 502 }))).toContain('502');
	});
});

describe('requireCrewAccess', () => {
	it('passes a caller who may get the crew, using their own token', async () => {
		expect(await asCaller(() => requireCrewAccess('ns', 'c'))).toBeNull();
		expect(mocks.getCrew).toHaveBeenCalledWith('ns', 'c');
	});

	it('answers 403 when RBAC refuses, and 404 when the crew is missing', async () => {
		mocks.getCrew.mockRejectedValueOnce({ code: 403 });
		expect((await requireCrewAccess('ns', 'c'))?.status).toBe(403);
		mocks.getCrew.mockRejectedValueOnce({ code: 404 });
		expect((await requireCrewAccess('ns', 'c'))?.status).toBe(404);
	});

	it('says 503, not 404, when the cluster cannot be asked', async () => {
		mocks.getCrew.mockRejectedValueOnce(new Error('connection refused'));
		expect((await requireCrewAccess('ns', 'c'))?.status).toBe(503);
	});

	it('gateRequest refuses bad names before any call', async () => {
		expect((await gateRequest('Bad_Name', 'c'))?.status).toBe(400);
		expect((await gateRequest('ns', 'c', '../x'))?.status).toBe(400);
		expect(mocks.getCrew).not.toHaveBeenCalled();
	});
});

describe('parseAsk', () => {
	it('keeps only the fields the gateway takes', () => {
		const parsed = parseAsk({ message: 'hi', conversationId: 'abc-1', timeZone: 'UTC', principal: { id: 'forged' }, extra: 1 });
		expect(parsed).toEqual({ ok: true, body: { message: 'hi', conversationId: 'abc-1', timeZone: 'UTC' } });
	});

	it.each([null, {}, { message: '   ' }, { message: 5 }, { message: 'x'.repeat(20_001) }, { message: 'a', conversationId: '../x' }])(
		'refuses %j',
		(input) => {
			expect(parseAsk(input).ok).toBe(false);
		}
	);
});

describe('accessReasonHeaders', () => {
	const request = (reason?: string) => new Request('https://x/', { headers: reason === undefined ? {} : { 'Kubemoot-Access-Reason': reason } });

	it('passes no header when the request carries none', () => {
		expect(accessReasonHeaders(request())).toEqual({ ok: true, headers: {} });
	});

	it('passes a trimmed reason of 1 to 200 characters', () => {
		expect(accessReasonHeaders(request('  ticket 42  '))).toEqual({ ok: true, headers: { 'Kubemoot-Access-Reason': 'ticket 42' } });
		expect(accessReasonHeaders(request('x'.repeat(200))).ok).toBe(true);
	});

	it('refuses a blank or a too long reason', () => {
		expect(accessReasonHeaders(request('   ')).ok).toBe(false);
		expect(accessReasonHeaders(request('x'.repeat(201))).ok).toBe(false);
	});
});
