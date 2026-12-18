import { afterEach, describe, expect, it, vi } from 'vitest';

const loadFromCluster = vi.fn();
const loadFromDefault = vi.fn();
const loadFromClusterAndUser = vi.fn();

vi.mock('@kubernetes/client-node', () => ({
	KubeConfig: class {
		loadFromCluster = loadFromCluster;
		loadFromDefault = loadFromDefault;
		loadFromClusterAndUser = loadFromClusterAndUser;
		getCurrentCluster = () => ({ name: 'c', server: 'https://k.test' });
	}
}));

async function freshClient() {
	vi.resetModules();
	return import('./client.js');
}

describe('which Kubernetes configuration the dashboard loads', () => {
	afterEach(() => {
		vi.unstubAllEnvs();
		loadFromCluster.mockReset();
		loadFromDefault.mockReset();
	});

	it('uses the in-cluster configuration when running in a pod', async () => {
		vi.stubEnv('KUBERNETES_SERVICE_HOST', 'kubernetes.default.svc');
		(await freshClient()).getKubeConfig();
		expect(loadFromCluster).toHaveBeenCalledOnce();
		expect(loadFromDefault).not.toHaveBeenCalled();
	});

	it('uses the default kubeconfig outside a cluster', async () => {
		vi.stubEnv('KUBERNETES_SERVICE_HOST', '');
		(await freshClient()).getKubeConfig();
		expect(loadFromDefault).toHaveBeenCalledOnce();
		expect(loadFromCluster).not.toHaveBeenCalled();
	});

	it('fails plainly when no configuration can be loaded', async () => {
		vi.stubEnv('KUBERNETES_SERVICE_HOST', '');
		loadFromDefault.mockImplementation(() => {
			throw new Error('no kubeconfig');
		});
		const client = await freshClient();
		expect(() => client.getKubeConfig()).toThrow('Unable to load Kubernetes configuration');
	});
});

describe('getKubeConfig is built for the request, from the signed-in person', () => {
	afterEach(() => {
		vi.unstubAllEnvs();
		loadFromDefault.mockReset();
		loadFromClusterAndUser.mockReset();
	});

	async function setup() {
		vi.stubEnv('KUBERNETES_SERVICE_HOST', '');
		const client = await freshClient();
		const identity = await import('../auth/identity.js');
		const { BearerToken } = await import('../auth/bearer-token.js');
		return { client, identity, BearerToken };
	}

	it('uses the ServiceAccount configuration outside a request that has a caller', async () => {
		const { client } = await setup();
		client.getKubeConfig();
		expect(loadFromClusterAndUser).not.toHaveBeenCalled();
	});

	it('builds a configuration with the caller token as the only credential, and one for each person', async () => {
		const { client, identity, BearerToken } = await setup();
		const call = (token: string) =>
			identity.runWithIdentity({ kind: 'caller', username: token, token: new BearerToken(token), ended: new AbortController().signal }, () => client.getKubeConfig());
		const a = call('token-a');
		const b = call('token-b');
		expect(a).not.toBe(b);
		expect(loadFromClusterAndUser).toHaveBeenCalledTimes(2);
		expect(loadFromClusterAndUser.mock.calls.map((c) => c[1].token)).toEqual(['token-a', 'token-b']);
	});
});
