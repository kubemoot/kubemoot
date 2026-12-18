// A choice on a page (a filter, a toggle) that this browser remembers, so the page opens the way the viewer
// left it. The page opens on the default first and calls restore() once mounted, so the server's render and
// the first browser render agree. Storage can be missing or refuse: the choice then holds for the visit only.

import { readItem, writeItem } from '#lib/safe-storage.js';

const PREFIX = 'kubemoot-dashboard-choice-';

export class StickyChoice<T extends string | boolean> {
	value = $state<T>() as T;
	readonly #key: string;
	readonly #fallback: T;
	readonly #accepts: (raw: unknown) => raw is T;

	constructor(name: string, fallback: T, accepts: (raw: unknown) => raw is T) {
		this.#key = PREFIX + name;
		this.#fallback = fallback;
		this.#accepts = accepts;
		this.value = fallback;
	}

	/** Reads the remembered choice; an entry that is not one the page accepts is ignored. */
	restore(): void {
		try {
			const text = readItem(this.#key);
			const raw: unknown = text === null || text === undefined ? undefined : JSON.parse(text);
			this.value = this.#accepts(raw) ? raw : this.#fallback;
		} catch {
			this.value = this.#fallback;
		}
	}

	/** Sets and remembers the choice. */
	set(next: T): void {
		this.value = next;
		writeItem(this.#key, JSON.stringify(next));
	}
}

export const isFlag = (raw: unknown): raw is boolean => typeof raw === 'boolean';
export const isText = (raw: unknown): raw is string => typeof raw === 'string' && raw.length <= 200;
export const oneOf =
	<T extends string>(allowed: readonly T[]) =>
	(raw: unknown): raw is T =>
		typeof raw === 'string' && (allowed as readonly string[]).includes(raw);
