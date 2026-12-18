import { describe, expect, it } from 'vitest';
import { classify, isNetworkMessage, likelyReason } from './error-reason.js';

const NETWORK = 'could not be reached';

describe('likelyReason', () => {
	const cases: { name: string; failure: Parameters<typeof likelyReason>[0]; contains: string }[] = [
		{ name: 'a fetch that threw', failure: { message: 'Failed to fetch', network: true }, contains: NETWORK },
		{ name: 'the browser text alone', failure: { message: 'Failed to fetch' }, contains: 'port-forward' },
		{ name: 'Safari text', failure: { message: 'Load failed' }, contains: NETWORK },
		{ name: 'Firefox text', failure: { message: 'NetworkError when attempting to fetch resource.' }, contains: NETWORK },
		{ name: '401', failure: { message: 'x', status: 401 }, contains: 'Sign in again' },
		{ name: '403', failure: { message: 'x', status: 403 }, contains: 'permissions do not allow' },
		{ name: '404', failure: { message: 'x', status: 404 }, contains: 'no longer exists' },
		{ name: '500 with the server message', failure: { message: 'etcd is slow', status: 500 }, contains: 'The server said: etcd is slow' },
		{ name: '503', failure: { message: 'down', status: 503 }, contains: 'Kubernetes API failed' },
		{ name: 'a timeout', failure: { message: 'aborted', timedOut: true }, contains: 'timed out' },
		{ name: 'a 418', failure: { message: 'teapot', status: 418 }, contains: 'Unknown' },
		{ name: 'nothing known', failure: { message: 'odd' }, contains: 'Unknown' }
	];
	it.each(cases)('$name', ({ failure, contains }) => {
		expect(likelyReason(failure)).toContain(contains);
	});
});

describe('classify', () => {
	it('flags the browser text as a network failure only when no answer came', () => {
		expect(classify({ message: 'Failed to fetch' }).network).toBe(true);
		expect(classify({ message: 'Failed to fetch', status: 502 }).network).toBeUndefined();
		expect(classify({ message: 'Failed to fetch', timedOut: true }).network).toBeUndefined();
		expect(isNetworkMessage('Not found')).toBe(false);
	});
});
