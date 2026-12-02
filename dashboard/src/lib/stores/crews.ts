import { writable } from 'svelte/store';
import type { CrewEntry } from '#lib/crew-display-name.js';
import { NO_CATALOG, type CatalogAccess, type MootEntry } from '#lib/moot-directory.js';
import { canListAcrossNamespaces, catalogAccess } from './resource-namespace.js';

/**
 * The crews deployed in the cluster (namespace, technical name, display name),
 * loaded once by the root layout. The top-bar selector and the pages read it to
 * scope by crew and to show display names beside crew references.
 */
export const crewDirectory = writable<CrewEntry[]>([]);

/** The Moots the person may read, one for each namespace that holds crews; loaded with the crews. */
export const mootDirectory = writable<MootEntry[]>([]);

/** The catalog access an answer holds; anything malformed is no access. */
function readCatalog(value: unknown): CatalogAccess {
	const found = value as { namespace?: unknown; kinds?: unknown } | null;
	if (typeof found?.namespace !== 'string' || !Array.isArray(found.kinds)) return NO_CATALOG;
	return { namespace: found.namespace, kinds: found.kinds.filter((k): k is string => typeof k === 'string') };
}

/**
 * Fills crewDirectory and mootDirectory from the namespaces endpoint (`{ crews, moots }`).
 * Any failure or unexpected body leaves both empty. An answer that arrives after
 * `current()` has turned false (the person signed out or in again meanwhile) is dropped.
 */
export async function loadCrewDirectory(fetchFn: typeof fetch, url: string, current: () => boolean = () => true): Promise<void> {
	let crews: CrewEntry[] = [];
	let moots: MootEntry[] = [];
	let listsAcross = false;
	let catalog: CatalogAccess = NO_CATALOG;
	try {
		const res = await fetchFn(url);
		const body = (await res.json()) as { crews?: unknown; moots?: unknown; listsAcrossNamespaces?: unknown; catalog?: unknown } | null;
		if (Array.isArray(body?.crews)) crews = body.crews as CrewEntry[];
		if (Array.isArray(body?.moots)) moots = body.moots as MootEntry[];
		listsAcross = body?.listsAcrossNamespaces === true;
		catalog = readCatalog(body?.catalog);
	} catch {
		crews = [];
		moots = [];
	}
	if (!current()) return;
	crewDirectory.set(crews);
	mootDirectory.set(moots);
	canListAcrossNamespaces.set(listsAcross);
	catalogAccess.set(catalog);
}
