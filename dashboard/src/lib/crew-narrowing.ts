// Narrowing a list page to one crew. What a crew owns is read from what each object already carries:
// the kubemoot.ai/crew label (agents), spec.crewRef (fitness tests and suites), spec.crew (recruitments),
// the crew's own name, spec.promptRefs of a crew or agent (prompt modules of the crew and agent layers)
// and spec.schedulingPolicyRef of a crew (the scheduling policies it names). An object nobody ties to a crew (a skill, a base or archetype
// prompt module) is shared by every crew of its Moot: it stays listed under any crew and is marked.

export const CREW_LABEL = 'kubemoot.ai/crew';

/** The part of an object the owner rules read. */
export interface OwnedObject {
	metadata: { name: string; namespace?: string; labels?: Record<string, string> };
	spec?: unknown;
}

interface SpecShape {
	crew?: string;
	crewRef?: string;
	promptRefs?: string[];
	prompt?: { promptRefs?: string[] };
	schedulingPolicyRef?: string;
}

function specOf(obj: OwnedObject): SpecShape {
	const spec: unknown = obj.spec;
	return typeof spec === 'object' && spec !== null ? spec : {};
}
const promptRefsOf = (obj: OwnedObject): string[] => specOf(obj).prompt?.promptRefs ?? specOf(obj).promptRefs ?? [];

/** The crews and agents of the namespace, which a prompt module's owners are read from. */
export interface OwnerContext {
	crews: readonly OwnedObject[];
	agents: readonly OwnedObject[];
}

const NO_CONTEXT: OwnerContext = { crews: [], agents: [] };

/** The prompt layers whose modules a crew or an agent lists itself; the rest are shared. */
const LAYER_LABEL = 'kubemoot.ai/layer';
const OWNED_LAYERS = new Set(['crew', 'agent', '']);

function moduleOwners(module: OwnedObject, context: OwnerContext): string[] {
	const layer = module.metadata.labels?.[LAYER_LABEL] ?? '';
	if (!OWNED_LAYERS.has(layer)) return [];
	const namespace = module.metadata.namespace;
	const here = (o: OwnedObject) => o.metadata.namespace === namespace;
	const byCrew = context.crews.filter((c) => here(c) && promptRefsOf(c).includes(module.metadata.name)).map((c) => c.metadata.name);
	const byAgent = context.agents
		.filter((a) => here(a) && promptRefsOf(a).includes(module.metadata.name))
		.map((a) => a.metadata.labels?.[CREW_LABEL] ?? '');
	return [...byCrew, ...byAgent].filter((name) => name !== '');
}

/** The crews of the policy's namespace that name it in spec.schedulingPolicyRef. */
function policyOwners(policy: OwnedObject, context: OwnerContext): string[] {
	return context.crews
		.filter((c) => c.metadata.namespace === policy.metadata.namespace && specOf(c).schedulingPolicyRef === policy.metadata.name)
		.map((c) => c.metadata.name);
}

/** The crews that own an object of a kind; empty when it is shared by every crew of its Moot. */
export function ownerCrews(plural: string, obj: OwnedObject, context: OwnerContext = NO_CONTEXT): string[] {
	const labelled = obj.metadata.labels?.[CREW_LABEL];
	const spec = specOf(obj);
	const bySpec: Record<string, string | undefined> = {
		crews: obj.metadata.name,
		recruitments: spec.crew,
		crewfitnesses: spec.crewRef,
		crewfitnesssuites: spec.crewRef
	};
	const named = labelled ?? bySpec[plural];
	if (named) return [named];
	if (plural === 'crewschedulingpolicies') return policyOwners(obj, context);
	return plural === 'promptmodules' ? moduleOwners(obj, context) : [];
}

/** An object in a narrowed list; `shared` marks one that belongs to no one crew. */
export interface Narrowed<T> {
	item: T;
	shared: boolean;
}

/**
 * The objects a crew's page shows: its own, and the shared ones marked. No crew chosen ('' is All)
 * lists everything with nothing marked.
 */
export function narrowToCrew<T extends OwnedObject>(plural: string, items: readonly T[], crew: string, context: OwnerContext = NO_CONTEXT): Narrowed<T>[] {
	if (crew === '') return items.map((item) => ({ item, shared: false }));
	return items.flatMap((item): Narrowed<T>[] => {
		const owners = ownerCrews(plural, item, context);
		if (owners.length === 0) return [{ item, shared: true }];
		return owners.includes(crew) ? [{ item, shared: false }] : [];
	});
}

/** The kinds whose objects name the Moot (namespace) they serve in spec.namespace, though they live in the cluster. */
export function mootOfCluster(plural: string, obj: OwnedObject): string | null {
	if (plural !== 'busaccesses') return null;
	return ((obj.spec ?? {}) as { namespace?: string }).namespace ?? null;
}

/** Whether a cluster-scoped object serves the chosen Moot ('' is All). */
export function inMoot(plural: string, obj: OwnedObject, namespace: string): boolean {
	if (namespace === '') return true;
	const served = mootOfCluster(plural, obj);
	return served === null || served === namespace;
}
