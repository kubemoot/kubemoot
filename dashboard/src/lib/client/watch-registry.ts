import { resolve } from '$app/paths';
import { trackWatch } from '#lib/stores/connection.js';

/** What a subscriber hears from a watch stream. */
export interface WatchListener {
	/** One message of the stream: the raw `data` of a server-sent event. */
	message: (data: string) => void;
	/** The stream opened (true) or dropped (false); called at once with the current state. */
	status?: (open: boolean) => void;
}

interface Entry {
	source: EventSource;
	open: boolean;
	listeners: Set<WatchListener>;
}

const entries = new Map<string, Entry>();

function connect(plural: string, namespace: string, key: string): Entry {
	const path = resolve('/api/kubemoot/watch/[plural]', { plural });
	const source = new EventSource(`${path}?namespace=${namespace}`);
	trackWatch(source, path);
	const entry: Entry = { source, open: false, listeners: new Set() };
	const announce = (open: boolean) => {
		entry.open = open;
		for (const l of entry.listeners) l.status?.(open);
	};
	source.addEventListener('open', () => announce(true));
	source.addEventListener('error', () => announce(false));
	source.onmessage = (e) => {
		// A snapshot: a listener that unsubscribes or subscribes while a message is delivered does not
		// change who receives that message.
		for (const l of Array.from(entry.listeners)) l.message(e.data);
	};
	entries.set(key, entry);
	return entry;
}

/**
 * Subscribes to the watch stream of a kind in a namespace. Every subscriber of the same kind and namespace,
 * list pages and detail pages alike, shares one EventSource, so a person with several pages open does not
 * use up the browser's connections to the origin. The last unsubscribe closes the stream.
 */
export function subscribeWatch(plural: string, namespace: string, listener: WatchListener): () => void {
	if (typeof EventSource === 'undefined') return () => {};
	const key = `${plural}?${namespace}`;
	const entry = entries.get(key) ?? connect(plural, namespace, key);
	entry.listeners.add(listener);
	if (entry.open) listener.status?.(true);
	return () => {
		entry.listeners.delete(listener);
		if (entry.listeners.size > 0 || entries.get(key) !== entry) return;
		entry.source.close();
		entries.delete(key);
	};
}
