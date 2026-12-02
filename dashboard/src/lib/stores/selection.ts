import { derived, writable } from 'svelte/store';
import { crewEntry } from '#lib/crew-display-name.js';
import { tryCrewScope, type CrewScope } from '#lib/crewScope.js';
import { readItem, writeItem } from '#lib/safe-storage.js';
import { crewDirectory } from './crews.js';
import { namespace } from './namespace.js';

const CREW_KEY = 'kubemoot-dashboard-crew';

function createCrewStore() {
	const { subscribe, set } = writable<string>(readItem(CREW_KEY) ?? '');
	return {
		subscribe,
		set: (value: string) => {
			writeItem(CREW_KEY, value);
			set(value);
		}
	};
}

/** The chosen crew, by its technical name, within the chosen Moot (the `namespace` store); '' leaves the Moot's first crew. */
export const crew = createCrewStore();

/** The chosen crew as a namespace and name, or null when none is chosen (a person who may read no Moot). */
export const selectedScope = derived([namespace, crew, crewDirectory], ([$namespace, $crew, $directory]): CrewScope | null => {
	if ($namespace === '') return null;
	const entry = ($crew ? crewEntry($directory, $namespace, $crew) : undefined) ?? crewEntry($directory, $namespace);
	return tryCrewScope($namespace, entry?.crew);
});
