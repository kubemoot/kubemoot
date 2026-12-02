// The Moots a person may read, as the top-bar selector and the Moot page show them. A Moot is a
// namespace's one door; a namespace that holds crews and no Moot runs on built-in defaults, and
// is listed under its own name, marked as having no Moot. The server builds the entries with the
// person's own token (a namespace they may not read is never in them); the browser only reads them.

import type { CrewEntry } from '#lib/crew-display-name.js';
import { NO_MOOT_REASON } from '#lib/crew-phase.js';
import type { Condition } from '#lib/types/kubemoot.js';

/** A namespace the person may read, as a Moot of the selector. */
export interface MootEntry {
	namespace: string;
	/** The namespace holds crews and no Moot: its crews run on built-in defaults. */
	noMoot: boolean;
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

/** Whether a namespace's crews all say they run on defaults, which means the namespace has no Moot. */
export function hasNoMoot(crews: readonly { status?: { conditions?: Condition[] } }[]): boolean {
	return crews.length > 0 && crews.every((c) => c.status?.conditions?.find((k) => k.type === 'Moot')?.reason === NO_MOOT_REASON);
}

/** What the selector shows for a Moot: its namespace, marked when the namespace has none. */
export function mootOptionLabel(entry: MootEntry): string {
	return entry.noMoot ? `${entry.namespace} (no Moot)` : entry.namespace;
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

/** A Moot as the Moot page lists it. A namespace the person may read but whose Moot they may not is `denied`. */
export interface MootRow {
	namespace: string;
	state: 'found' | 'none' | 'denied' | 'error';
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
