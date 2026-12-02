// The two linked choices of the top bar: a Moot, then a crew of that Moot. There is no "All" at
// either level: a person who may read at least one Moot always has one chosen, and one of its
// crews. A choice that no longer exists (a crew removed, a namespace the person lost the right to
// read) gives way to the first that does. The choice lives in the address (?moot= and ?crew=) and
// in the browser, so a link reproduces it and a reload keeps it.

import type { CrewEntry } from '#lib/crew-display-name.js';
import { crewsOfMoot, type MootEntry } from '#lib/moot-directory.js';

export interface Selection {
	/** The chosen Moot, by its namespace; '' when the person may read none. */
	namespace: string;
	/** The chosen crew, by its technical name; '' when the Moot has none. */
	crew: string;
}

export const NO_SELECTION: Selection = { namespace: '', crew: '' };

const MOOT_PARAM = 'moot';
const CREW_PARAM = 'crew';

/** The choice a person wants: the address wins over what the browser remembered. */
export function wantedSelection(search: string, remembered: Selection): Selection {
	const params = new URLSearchParams(search);
	const namespace = params.get(MOOT_PARAM);
	if (!namespace) return remembered;
	return { namespace, crew: params.get(CREW_PARAM) ?? '' };
}

/** The wanted choice made valid: the Moot if it is listed, else the first; the crew if the Moot has it, else its first. */
export function resolveSelection(wanted: Selection, crews: readonly CrewEntry[], moots: readonly MootEntry[]): Selection {
	const moot = moots.find((m) => m.namespace === wanted.namespace) ?? moots[0];
	if (!moot) return NO_SELECTION;
	const inside = crewsOfMoot(crews, moot.namespace);
	const crew = inside.find((c) => c.crew === wanted.crew) ?? inside[0];
	return { namespace: moot.namespace, crew: crew?.crew ?? '' };
}

/** Whether two choices are the same. */
export function sameSelection(a: Selection, b: Selection): boolean {
	return a.namespace === b.namespace && a.crew === b.crew;
}

/** A copy of the query with the choice written in; other parameters stay. */
export function withSelection(search: string, selection: Selection): URLSearchParams {
	const next = new URLSearchParams(search);
	next.delete(MOOT_PARAM);
	next.delete(CREW_PARAM);
	if (selection.namespace) next.set(MOOT_PARAM, selection.namespace);
	if (selection.crew) next.set(CREW_PARAM, selection.crew);
	return next;
}
