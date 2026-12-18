// What an archetype page and the Crew and Moot pages show of archetypes: who uses one, which archetype
// applies to a Crew or a Moot and what the operator said about resolving it, and a signal's flags in words.

import type { ArchetypeSignal, Condition, Crew, CrewArchetype, Moot, MootSpec } from '#lib/types/kubemoot.js';

/** The condition type the operator sets on a Crew and a Moot to say which archetype applies. */
export const ARCHETYPE_RESOLVED = 'ArchetypeResolved';

/** The archetype of a Crew or Moot as the page shows it: the name that applies, and the operator's message about it. */
export interface ResolvedArchetype {
	/** The archetype that applies (status.archetype); null when the operator has not resolved one. */
	name: string | null;
	/** What the object asked for (spec.archetype), null when it names none. */
	named: string | null;
	status: Condition['status'] | null;
	reason: string | null;
	/** What the operator said about resolving the archetype (the ArchetypeResolved condition's message). */
	message: string | null;
}

function resolved(applies: string | undefined, named: string | undefined, conditions: readonly Condition[] | undefined): ResolvedArchetype {
	const c = conditions?.find((x) => x.type === ARCHETYPE_RESOLVED);
	return {
		name: applies || null,
		named: named || null,
		status: c?.status ?? null,
		reason: c?.reason || null,
		message: c?.message || null
	};
}

export function crewArchetypeOf(crew: Crew): ResolvedArchetype {
	return resolved(crew.status?.archetype, crew.spec?.archetype?.name, crew.status?.conditions);
}

export function mootArchetypeOf(moot: Moot): ResolvedArchetype {
	return resolved(moot.status?.archetype, moot.spec?.archetype?.name, moot.status?.conditions);
}

/** The CrewArchetypes a Moot allows; none listed allows any. */
export function allowedCrewArchetypes(spec: MootSpec | undefined): string[] {
	return Array.isArray(spec?.allowedCrewArchetypes) ? spec.allowedCrewArchetypes : [];
}

/** The crews that run on a CrewArchetype, as namespace/name, sorted. */
export function crewsOnArchetype(archetype: string, crews: readonly Crew[]): string[] {
	return crews
		.filter((c) => c.status?.archetype === archetype)
		.map((c) => `${c.metadata.namespace ?? ''}/${c.metadata.name}`)
		.sort((a, b) => a.localeCompare(b));
}

/** The Moots that run on a MootArchetype, by name, sorted. */
export function mootsOnArchetype(archetype: string, moots: readonly Moot[]): string[] {
	return moots
		.filter((m) => m.status?.archetype === archetype)
		.map((m) => m.metadata.name)
		.sort((a, b) => a.localeCompare(b));
}

/** A signal's flags, in words, for the table. */
export function signalFlags(signal: ArchetypeSignal): string[] {
	const flags: string[] = [];
	// A signal ends the agent's say unless it declares terminal: false.
	flags.push(signal.terminal === false ? 'not final' : 'final');
	if (signal.addressed) flags.push('addressed to an agent');
	if (signal.startsRecheck) flags.push('starts a recheck');
	return flags;
}

/** One group of behavior files: the files every role takes, or the files of one role. */
export interface FileGroup {
	role: string | null;
	files: string[];
}

/** The files of a CrewArchetype by role, the files of no role first. */
export function filesByRole(status: CrewArchetype['status']): FileGroup[] {
	const groups = (status?.files ?? []).map((g) => ({ role: g.role || null, files: [...(g.files ?? [])].sort((a, b) => a.localeCompare(b)) }));
	return groups.sort((a, b) => (a.role ?? '').localeCompare(b.role ?? ''));
}

/** The review settings as label and value pairs; a field the archetype leaves unset is not listed. */
export function settingsOf(block: Record<string, unknown> | undefined): { label: string; value: string }[] {
	return Object.entries(block ?? {})
		.filter(([, v]) => v !== undefined && v !== null && v !== '')
		.map(([k, v]) => ({ label: k, value: String(v) }));
}

/** A condition as the page lists it: its type, whether it holds, and the operator's words. */
export interface ConditionRow {
	type: string;
	status: Condition['status'];
	reason: string;
	message: string;
}

export function conditionRows(conditions: readonly Condition[] | undefined): ConditionRow[] {
	return (conditions ?? []).map((c) => ({ type: c.type, status: c.status, reason: c.reason ?? '', message: c.message ?? '' }));
}

/** A condition's status as the badge that shows it. */
export function conditionBadge(status: Condition['status']): 'success' | 'error' | 'unknown' {
	if (status === 'True') return 'success';
	return status === 'False' ? 'error' : 'unknown';
}
