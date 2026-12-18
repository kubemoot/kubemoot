import { errorOnFailure, loadingOnStart, type ErrorContext } from '#lib/client/refresh-state.js';

/**
 * Loads one resource for a detail page by the rules every page shares: the loading mark shows only while
 * nothing is held, a refresh replaces the data in place, and a failed refresh keeps what is on screen.
 *
 * Usage: `const detail = new DetailLoader<Skill>('skill');` then call `detail.load(url)` from an $effect that
 * reads the name, the namespace and the refresh trigger.
 */
export class DetailLoader<T> {
	resource = $state<T | null>(null);
	loading = $state(true);
	error = $state<string | null>(null);
	/** The call behind `error`, for the error report. */
	errorContext = $state<ErrorContext | null>(null);
	#loaded = false;
	readonly #what: string;

	/** `what` is the kind in words, for the failure message ("skill"). */
	constructor(what: string) {
		this.#what = what;
	}

	async load(url: string): Promise<void> {
		this.loading = loadingOnStart(this.#loaded);
		this.error = null;
		const context: ErrorContext = { method: 'GET', path: url };
		this.errorContext = context;
		try {
			const res = await fetch(url);
			context.status = res.status;
			const data = await res.json();
			if (!res.ok || data?.error) throw new Error(typeof data?.error === 'string' ? data.error : `The ${this.#what} was not found`);
			this.resource = data as T;
			this.errorContext = null;
		} catch (e) {
			this.error = errorOnFailure(this.#loaded, e, `Failed to fetch ${this.#what}`);
		} finally {
			this.#loaded = this.#loaded || this.error === null;
			this.loading = false;
		}
	}
}
