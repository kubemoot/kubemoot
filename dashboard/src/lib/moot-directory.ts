// The Moots a person may read, as the top-bar selector and the Moot page show them. A Moot is a
// namespace's one door, and every namespace that holds crews has one. The server builds the entries
// with the person's own token (a namespace they may not read is never in them); the browser only
// reads them.

import type { CrewEntry } from '#lib/crew-display-name.js';
import type { Condition } from '#lib/types/kubemoot.js';

/** A namespace the person may read, as a Moot of the selector. */
export interface MootEntry {
	/** The Moot's name, the project's: its namespace is derived from it by the Moot's pattern. */
	name: string;
	namespace: string;
	/** The person may list every caller's conversations here (the door audits each use). */
	canListAll: boolean;
}

/** What /api/namespaces answers: the crews the person may read, and the Moot of each namespace they sit in. */
export interface CrewDirectory {
	crews: CrewEntry[];
	moots: MootEntry[];
	/** The person may list across namespaces, which the resource pages' "All namespaces" does. */
	listsAcrossNamespaces: boolean;
	/** Where the shared catalog lives and which of its kinds the person may list there. */
	catalog: CatalogAccess;
}

/** The operator's namespace, which holds the shared catalog, and the catalog kinds (plurals) the person may list in it. */
export interface CatalogAccess {
	namespace: string;
	kinds: string[];
}

/** No catalog access: what a failed read or an older answer means. */
export const NO_CATALOG: CatalogAccess = { namespace: '', kinds: [] };

/** What the selector shows for a Moot: its name, and its namespace when that is another name. */
export function mootOptionLabel(entry: MootEntry): string {
	return entry.name && entry.name !== entry.namespace ? `${entry.name} (${entry.namespace})` : entry.namespace;
}

/** The crews of one Moot, in the order given. */
export function crewsOfMoot(crews: readonly CrewEntry[], namespace: string): CrewEntry[] {
	return crews.filter((c) => c.namespace === namespace);
}

/** The conditions of a Moot the page shows, in this order. */
export const MOOT_CONDITIONS = ['Ready', 'Authentication', 'Bus', 'Store'] as const;

/** One condition of a Moot as the page reads it. */
export interface MootConditionView {
	type: (typeof MOOT_CONDITIONS)[number];
	/** True, False, or Unknown when the operator has not recorded it. */
	status: 'True' | 'False' | 'Unknown';
	message: string;
}

/** A Moot as the Moot page lists it. A namespace the person may read crews in but whose Moot the list does not show is `error`. */
export interface MootRow {
	/** The Moot's name; the namespace's name when no Moot is listed for it. */
	name: string;
	namespace: string;
	state: 'found' | 'denied' | 'error';
	doorAddress: string;
	crews: string[];
	conditions: MootConditionView[];
}

/** The four conditions of a Moot, each as it is recorded or Unknown with no message. */
export function conditionViews(conditions: readonly Condition[] | undefined): MootConditionView[] {
	return MOOT_CONDITIONS.map((type) => {
		const found = conditions?.find((c) => c.type === type);
		return { type, status: found?.status ?? 'Unknown', message: found?.message ?? '' };
	});
}
