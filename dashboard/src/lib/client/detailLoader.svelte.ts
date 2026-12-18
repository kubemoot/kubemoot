import { resolve } from '$app/paths';
import { trackWatch } from '#lib/stores/connection.js';
import { errorOnFailure, fetchRecorded, loadingOnStart, type ErrorContext } from '#lib/client/refresh-state.js';

interface Versioned {
	metadata?: { name?: string; namespace?: string; resourceVersion?: string };
}

/** True when `next` is the object `current` already is: the same resourceVersion, so nothing changed. */
export function sameVersion(current: Versioned | null, next: Versioned | null): boolean {
	const held = current?.metadata?.resourceVersion;
	return held !== undefined && held === next?.metadata?.resourceVersion;
}

interface WatchEvent {
	type?: string;
	object?: Versioned;
}

/**
 * Loads one resource for a detail page by the rules every page shares: the loading mark shows only while
 * nothing is held, a refresh replaces the data in place, and a failed refresh keeps what is on screen.
 *
 * Usage: `const detail = new DetailLoader<Skill>('skill');` then call `detail.load(url)` from an $effect that
 * reads the name, the namespace and the refresh trigger.
 */
export class DetailLoader<T extends Versioned = Versioned> {
	resource = $state<T | null>(null);
	loading = $state(true);
	error = $state<string | null>(null);
	/** The call behind `error`, for the error report. */
	errorContext = $state<ErrorContext | null>(null);
	/** True while the object's watch is open: the page then follows pushed changes and the poll stands down. */
	watching = $state(false);
	#loaded = false;
	#followed = '';
	readonly #what: string;

	/** `what` is the kind in words, for the failure message ("skill"). */
	constructor(what: string) {
		this.#what = what;
	}

	async load(url: string): Promise<void> {
		this.loading = loadingOnStart(this.#loaded);
		this.error = null;
		try {
			const res = await fetchRecorded(url, url, (c) => (this.errorContext = c));
			const data = await res.json();
			if (!res.ok || data?.error) throw new Error(typeof data?.error === 'string' ? data.error : `The ${this.#what} was not found`);
			this.#hold(data as T);
			this.errorContext = null;
		} catch (e) {
			this.error = errorOnFailure(this.#loaded, e, `Failed to fetch ${this.#what}`);
		} finally {
			this.#loaded = this.#loaded || this.error === null;
			this.loading = false;
		}
	}

	/** Takes new data only when it is a new version of the object, so an unchanged refresh reassigns nothing. */
	#hold(next: T): void {
		if (sameVersion(this.resource, next)) return;
		this.resource = next;
	}

	/**
	 * Polls only when no watch is open: call it from the $effect that reads the refresh trigger. While the
	 * watch runs, the push carries every change and a poll would only repeat it.
	 */
	refresh(url: string): Promise<void> {
		return this.watching ? Promise.resolve() : this.load(url);
	}

	/**
	 * Follows the object through the dashboard's watch stream and folds each change into `resource` in place.
	 * Returns the cleanup for an $effect. Without EventSource, or while the stream is down, `watching` stays
	 * false and `refresh` polls instead. `namespace` is empty for a kind that belongs to the cluster.
	 */
	follow(plural: string, name: string, namespace: string): () => void {
		if (typeof EventSource === 'undefined') return () => {};
		const path = resolve('/api/kubemoot/watch/[plural]', { plural });
		const key = `${plural}/${namespace}/${name}`;
		this.#followed = key;
		const es = new EventSource(`${path}?namespace=${namespace}`);
		trackWatch(es, path);
		es.addEventListener('open', () => (this.watching = true));
		es.addEventListener('error', () => (this.watching = false));
		es.onmessage = (e) => this.#onEvent(e.data, name, namespace, key);
		return () => {
			es.close();
			if (this.#followed === key) this.watching = false;
		};
	}

	#onEvent(raw: string, name: string, namespace: string, key: string): void {
		if (this.#followed !== key) return;
		const ev = parseEvent(raw);
		if (!ev?.object || !isObject(ev.object, name, namespace)) return;
		if (ev.type === 'DELETED') {
			this.error = `The ${this.#what} was deleted`;
		} else if (ev.type === 'ADDED' || ev.type === 'MODIFIED') {
			this.#hold(ev.object as T);
			this.error = null;
		}
	}
}

function parseEvent(raw: string): WatchEvent | null {
	try {
		return JSON.parse(raw);
	} catch {
		return null; // a heartbeat or a malformed line
	}
}

/** Whether a watch event's object is the one the page shows (a cluster-scoped object has no namespace). */
function isObject(object: Versioned, name: string, namespace: string): boolean {
	const meta = object.metadata;
	if (meta?.name !== name) return false;
	return !namespace || !meta.namespace || meta.namespace === namespace;
}
