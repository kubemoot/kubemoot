// @vitest-environment node
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ readableDirectory: vi.fn(), readableMoots: vi.fn(), getMoot: vi.fn(), guardNamespace: vi.fn() }));
vi.mock('#lib/server/k8s/readable.js', () => ({ readableDirectory: mocks.readableDirectory, readableMoots: mocks.readableMoots }));
vi.mock('#lib/server/k8s/index.js', () => ({ getMoot: mocks.getMoot }));
vi.mock('#lib/server/scope.js', () => ({ guardNamespace: mocks.guardNamespace }));

import { GET as namespacesGET } from './namespaces/+server';
import { GET as mootsGET } from './moots/+server';
import { GET as mootGET } from './kubemoot/moots/[name]/+server';

type Call = (event: unknown) => Promise<Response>;
const call = (handler: unknown, event: Record<string, unknown>) => (handler as Call)(event);
const denied = Object.assign(new Error('forbidden'), { code: 403 });

beforeEach(() => {
	for (const m of Object.values(mocks)) m.mockReset();
	mocks.guardNamespace.mockResolvedValue(null);
});

describe('GET /api/namespaces', () => {
	it('answers the crews and the Moots the person may read, never cached', async () => {
		const dir = { crews: [{ namespace: 'a', crew: 'x', displayName: 'X' }], moots: [{ namespace: 'a', canListAll: true }] };
		mocks.readableDirectory.mockResolvedValue(dir);
		const res = await call(namespacesGET, {});
		expect(await res.json()).toEqual(dir);
		expect(res.headers.get('Cache-Control')).toBe('no-store');
	});

	it('answers a Kubernetes refusal in words with its status', async () => {
		mocks.readableDirectory.mockRejectedValue(denied);
		expect((await call(namespacesGET, {})).status).toBe(403);
	});
});

describe('GET /api/moots', () => {
	it('answers the Moot rows', async () => {
		mocks.readableMoots.mockResolvedValue([{ namespace: 'a', state: 'denied' }]);
		expect(await (await call(mootsGET, {})).json()).toEqual({ moots: [{ namespace: 'a', state: 'denied' }] });
	});

	it('answers a failure with its status', async () => {
		mocks.readableMoots.mockRejectedValue(denied);
		expect((await call(mootsGET, {})).status).toBe(403);
	});
});

describe('GET /api/kubemoot/moots/<name>', () => {
	const event = (name: string) => ({ params: { name } });

	it('reads the Moot by its name among those the person may see, with no namespace asked for', async () => {
		mocks.getMoot.mockResolvedValue({ kind: 'Moot', status: { namespace: 'team-a' } });
		expect(await (await call(mootGET, event('pilot'))).json()).toEqual({ kind: 'Moot', status: { namespace: 'team-a' } });
		expect(mocks.getMoot).toHaveBeenCalledWith('pilot');
		expect(mocks.guardNamespace).toHaveBeenCalledWith('team-a');
	});

	it('is the scope response for a Moot whose namespace this instance does not serve', async () => {
		mocks.getMoot.mockResolvedValue({ kind: 'Moot', status: { namespace: 'kube-system' } });
		mocks.guardNamespace.mockResolvedValue(Response.json({ error: 'not found' }, { status: 404 }));
		expect((await call(mootGET, event('pilot'))).status).toBe(404);
	});

	it('answers 404 for a Moot the person may not see, as if it were not there', async () => {
		mocks.getMoot.mockRejectedValue(Object.assign(new Error('Moot x not found, or your account may not see it'), { code: 404 }));
		expect((await call(mootGET, event('x'))).status).toBe(404);
	});

	it('answers the refusal of the person account with its status', async () => {
		mocks.getMoot.mockRejectedValue(denied);
		expect((await call(mootGET, event('pilot'))).status).toBe(403);
	});
});
