import { writable } from 'svelte/store';
import type { CrewEntry } from '#lib/crew-display-name.js';
import type { MootEntry } from '#lib/moot-directory.js';
import { canListAcrossNamespaces } from './resource-namespace.js';

/**
 * The crews deployed in the cluster (namespace, technical name, display name),
 * loaded once by the root layout. The top-bar selector and the pages read it to
 * scope by crew and to show display names beside crew references.
 */
export const crewDirectory = writable<CrewEntry[]>([]);

/** The Moots the person may read, one for each namespace that holds crews; loaded with the crews. */
export const mootDirectory = writable<MootEntry[]>([]);

/**
 * Fills crewDirectory and mootDirectory from the namespaces endpoint (`{ crews, moots }`).
 * Any failure or unexpected body leaves both empty. An answer that arrives after
 * `current()` has turned false (the person signed out or in again meanwhile) is dropped.
 */
export async function loadCrewDirectory(fetchFn: typeof fetch, url: string, current: () => boolean = () => true): Promise<void> {
	let crews: CrewEntry[] = [];
	let moots: MootEntry[] = [];
	let listsAcross = false;
	try {
		const res = await fetchFn(url);
		const body = (await res.json()) as { crews?: unknown; moots?: unknown; listsAcrossNamespaces?: unknown } | null;
		if (Array.isArray(body?.crews)) crews = body.crews as CrewEntry[];
		if (Array.isArray(body?.moots)) moots = body.moots as MootEntry[];
		listsAcross = body?.listsAcrossNamespaces === true;
	} catch {
		crews = [];
		moots = [];
	}
	if (!current()) return;
	crewDirectory.set(crews);
	mootDirectory.set(moots);
	canListAcrossNamespaces.set(listsAcross);
}
