// What the Crew and scheduling policy pages show of the link between them. A Crew names its policy
// (spec.schedulingPolicyRef); a policy names no crew, so the crews that use one are read from the crews.

import type { Condition, Crew } from '#lib/types/kubemoot.js';

/** The condition type the operator sets on a Crew to say which scheduling policy applies. */
export const SCHEDULING_POLICY_RESOLVED = 'SchedulingPolicyResolved';

/** The scheduling policy of a Crew as the page shows it. */
export interface ResolvedSchedulingPolicy {
	/** The policy the crew names (spec.schedulingPolicyRef); null when it names none. */
	named: string | null;
	/** Why this applies: NamedPolicy, ArchetypeDefault, InstallDefault or PolicyNotFound; null before the operator resolves it. */
	reason: string | null;
	/** What the operator said about resolving it. */
	message: string | null;
	status: Condition['status'] | null;
}

const orNull = (v: string | undefined): string | null => v || null;

export function crewSchedulingPolicyOf(crew: Crew): ResolvedSchedulingPolicy {
	const c = crew.status?.conditions?.find((x) => x.type === SCHEDULING_POLICY_RESOLVED);
	return {
		named: orNull(crew.spec?.schedulingPolicyRef),
		reason: orNull(c?.reason),
		message: orNull(c?.message),
		status: c?.status ?? null
	};
}

/** Whether the crew's named policy exists: a named policy is a link unless the operator said it was not found. */
export function namedPolicyExists(p: ResolvedSchedulingPolicy): boolean {
	return p.named !== null && p.reason !== 'PolicyNotFound';
}

/** The crews of the policy's namespace that name it, as namespace/name, sorted. */
export function crewsUsingPolicy(policy: string, namespace: string, crews: readonly Crew[]): string[] {
	return crews
		.filter((c) => (c.metadata.namespace ?? '') === namespace && c.spec?.schedulingPolicyRef === policy)
		.map((c) => `${c.metadata.namespace ?? ''}/${c.metadata.name}`)
		.sort((a, b) => a.localeCompare(b));
}
