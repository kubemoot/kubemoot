import { resolve } from '$app/paths';
import { trackWatch } from '#lib/stores/connection.js';
import { fetchRecorded, type ErrorContext } from '#lib/client/refresh-state.js';

/** The CRD list endpoints under /api/kubemoot that a LiveList can read and watch. */
export type LivePlural =
	| 'agents'
	| 'busaccesses'
	| 'crewarchetypes'
	| 'crewschedulingpolicies'
	| 'mootarchetypes'
	| 'notificationsinks'
	| 'recruitments'
	| 'rerankmodels'
	| 'skills'
	| 'crewfitnesssuites'
	| 'crews'
	| 'embeddingmodels'
	| 'mcpcatalogs'
	| 'mcpgateways'
	| 'mcpqualitypolicies'
	| 'mcpservers'
	| 'modelservers'
	| 'models'
	| 'promptmodules'
	| 'ragsources';

interface K8sObj {
	metadata: { name: string; namespace?: string; creationTimestamp?: string };
}

/**
 * LiveList - a reusable push-based list for a kubemoot CRD page.
 *
 * Does one initial list fetch (fast first render), then attaches an EventSource
 * to /api/kubemoot/watch/{plural} and reconciles ADDED/MODIFIED/DELETED events
 * into a keyed list IN PLACE. Replaces per-page polling: realtime, flicker-free,
 * and near-zero idle server load (one watch per resource vs every client
 * polling on a timer). EventSource auto-reconnects, so it's self-healing.
 *
 * Usage in a +page.svelte:
 *   const live = new LiveList<Agent>('agents');
 *   onMount(() => { live.start($namespace); return () => live.stop(); });
 *   $effect(() => { live.setNamespace($namespace); });
 *   ...render live.items / live.loading / live.error
 */
export class LiveList<T extends K8sObj> {
	items = $state<T[]>([]);
	loading = $state(true);
	error = $state<string | null>(null);
	/** The call behind `error`, for the error report. */
	errorContext = $state<ErrorContext | null>(null);

	readonly #plural: LivePlural;
	#es: EventSource | null = null;
	#ns = '';
	#started = false;

	constructor(plural: LivePlural) {
		this.#plural = plural;
	}

	#key(o: K8sObj): string {
		return `${o.metadata.namespace ?? ''}/${o.metadata.name}`;
	}
	readonly #cmp = (a: T, b: T) =>
		(b.metadata.creationTimestamp ?? '').localeCompare(a.metadata.creationTimestamp ?? '') ||
		a.metadata.name.localeCompare(b.metadata.name);

	async #fetchInitial(silent: boolean) {
		if (!silent) this.loading = true;
		try {
			const listPath = resolve(`/api/kubemoot/${this.#plural}`);
			const res = await fetchRecorded(`${listPath}?namespace=${this.#ns}`, listPath, (c) => (this.errorContext = c));
			const data = await res.json();
			if (!res.ok) {
				// A refusal (403: not permitted, 401: sign in again) is said plainly in the view, never shown as an empty list.
				this.items = [];
				this.error = typeof data?.error === 'string' ? data.error : `The dashboard answered ${res.status}.`;
				return;
			}
			this.items = ((data.items as T[]) || []).slice().sort(this.#cmp);
			this.error = null;
			this.errorContext = null;
		} catch (e) {
			if (!silent) this.error = e instanceof Error ? e.message : 'Failed to load';
		} finally {
			if (!silent) this.loading = false;
		}
	}

	#connect() {
		this.#disconnect();
		this.#es = new EventSource(
			`${resolve('/api/kubemoot/watch/[plural]', { plural: this.#plural })}?namespace=${this.#ns}`
		);
		trackWatch(this.#es, resolve('/api/kubemoot/watch/[plural]', { plural: this.#plural }));
		this.#es.onmessage = (e) => {
			try {
				this.#apply(JSON.parse(e.data));
			} catch {
				// not an event (a heartbeat or malformed line)
			}
		};
		// EventSource auto-reconnects on error; no manual retry needed.
	}

	/** Folds one watch event into the list. */
	#apply(ev: { kind?: string; type?: string; object?: T; denied?: boolean; error?: string }) {
		if (ev.type === 'ERROR' && ev.denied && ev.error) {
			this.error = ev.error;
			return;
		}
		if (!ev.kind || !ev.object) return; // 'synced' / heartbeat markers
		const obj = ev.object;
		const k = this.#key(obj);
		if (ev.type === 'DELETED') {
			this.items = this.items.filter((x) => this.#key(x) !== k);
		} else if (ev.type === 'ADDED' || ev.type === 'MODIFIED') {
			const i = this.items.findIndex((x) => this.#key(x) === k);
			if (i >= 0) {
				this.items[i] = obj;
				this.items = [...this.items];
			} else {
				this.items = [...this.items, obj].sort(this.#cmp);
			}
		}
	}

	#disconnect() {
		this.#es?.close();
		this.#es = null;
	}

	/** Initial load + attach the live watch. Call from onMount. */
	start(ns: string) {
		this.#ns = ns;
		this.#started = true;
		this.#fetchInitial(false).then(() => this.#connect());
	}

	/** Re-point at a new namespace (no-op if unchanged). Call from a $effect on $namespace. */
	setNamespace(ns: string) {
		if (!this.#started || ns === this.#ns) return;
		this.#ns = ns;
		this.#fetchInitial(false).then(() => this.#connect());
	}

	/** Silent re-fetch (no loading flash) - for immediate feedback after a
	 * card-initiated mutation; the watch would also deliver the change shortly. */
	refresh() {
		this.#fetchInitial(true);
	}

	/** Close the watch. Call from the onMount cleanup. */
	stop() {
		this.#disconnect();
	}
}
