import { writable } from 'svelte/store';
import { isNetworkMessage } from '#lib/error-reason.js';

/** The request that found the dashboard server unreachable; null while the server answers. */
export interface ConnectionLoss {
	method: string;
	path: string;
	/** The browser's own message. */
	message: string;
}

export const connectionLost = writable<ConnectionLoss | null>(null);

function requestOf(input: RequestInfo | URL, init?: RequestInit): { method: string; url: string } {
	if (typeof input === 'string') return { method: init?.method ?? 'GET', url: input };
	if (input instanceof URL) return { method: init?.method ?? 'GET', url: input.href };
	return { method: init?.method ?? input.method, url: input.url };
}

/** Whether the address is the dashboard's own: a path, or an address on this page's origin. */
function isOwn(url: string, origin: string): boolean {
	return (url.startsWith('/') && !url.startsWith('//')) || url.startsWith(origin + '/');
}

/**
 * Wraps `fetch` so the dashboard knows whether its own server can be reached at all, from the
 * fetches the pages already make: a network failure of a request to the dashboard marks the
 * connection lost; any answer, whatever its status, marks it restored. Returns the undo.
 */
export function watchConnection(target: { fetch: typeof fetch; location: { origin: string } }): () => void {
	const original = target.fetch;
	target.fetch = async (input, init) => {
		const { method, url } = requestOf(input, init);
		try {
			const res = await original.call(target, input, init);
			connectionLost.set(null);
			return res;
		} catch (e) {
			if (e instanceof TypeError && isNetworkMessage(e.message) && isOwn(url, target.location.origin)) {
				connectionLost.set({ method, path: url, message: e.message });
			}
			throw e;
		}
	};
	return () => {
		target.fetch = original;
	};
}

/** EventSource.readyState while the browser retries a dropped stream. */
const WATCH_CONNECTING = 0;

/**
 * Feeds a watch (an EventSource) into the same connection state as fetch: a drop that the browser is
 * retrying marks the connection lost, and the next open clears it. A refusal that closes the stream
 * (a status the server sent) is not a lost connection.
 */
export function trackWatch(source: EventSource, path: string): void {
	source.addEventListener('error', () => {
		if (source.readyState === WATCH_CONNECTING) connectionLost.set({ method: 'GET', path, message: 'Watch connection dropped' });
	});
	source.addEventListener('open', () => connectionLost.set(null));
}
