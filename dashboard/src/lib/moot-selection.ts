// The two linked choices of the top bar: a Moot, then a crew of that Moot. A page that lists objects
// may offer "All" at either level (all Moots to a person who may list across namespaces, all crews of
// the chosen Moot); every other page has one Moot and one of its crews chosen. A choice that no longer exists (a crew removed, a namespace the person lost the right to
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

/** Where "All" is offered: all Moots (namespace ''), all crews of the Moot (crew ''). */
export interface AllowedAll {
	allMoots: boolean;
	allCrews: boolean;
}

export const NO_ALL: AllowedAll = { allMoots: false, allCrews: false };

/**
 * The wanted choice made valid: the Moot if it is listed, else the first; the crew if the Moot has it, else its
 * first. Where "All" is offered, an empty Moot or crew stays All.
 */
export function resolveSelection(wanted: Selection, crews: readonly CrewEntry[], moots: readonly MootEntry[], allowed: AllowedAll = NO_ALL): Selection {
	if (allowed.allMoots && wanted.namespace === '') return NO_SELECTION;
	const moot = moots.find((m) => m.namespace === wanted.namespace) ?? moots[0];
	if (!moot) return NO_SELECTION;
	return { namespace: moot.namespace, crew: resolveCrew(wanted.crew, crewsOfMoot(crews, moot.namespace), allowed.allCrews) };
}

/** The wanted crew if the Moot has it, else (or when All is not offered and none is wanted) the Moot's first; '' is All. */
function resolveCrew(wanted: string, inside: readonly CrewEntry[], allowAll: boolean): string {
	if (allowAll && wanted === '') return '';
	return (inside.find((c) => c.crew === wanted) ?? inside[0])?.crew ?? '';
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
