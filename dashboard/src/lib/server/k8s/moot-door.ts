// Where a namespace's door is. A namespace with a Moot has one discussion gateway, the Moot's door,
// and the Moot's status publishes its address; a namespace with no Moot has a gateway for each crew.
//
// Like every Kubernetes read the dashboard makes for a signed-in person, the reads use the person's
// own token, so their RBAC decides; the dashboard's ServiceAccount holds no right to read Moots.
// The crew, which the person must be allowed to get to ask it, says whether its namespace has a
// Moot (its Moot condition), so a namespace with none needs no right on Moots. A namespace with a
// Moot needs the person to be allowed to get it, and says so when they are not. The door checks the
// person on every call.

import { getCustomObjectsApi } from './client.js';
import { isDenied, kubeStatus } from './errors.js';
import { GROUP, VERSION, getCrew } from './kubemoot-crds.js';

import { mootCondition } from '#lib/crew-phase.js';

/** The one name a Moot may have: a namespace holds at most one. */
export const MOOT_NAME = 'moot';

/** The reason the operator gives a crew that runs its own door because its namespace has no Moot. */
const NO_MOOT_REASON = 'Defaulted';

/** The person's account may not read the namespace's Moot, so the dashboard cannot find its door. */
export class MootDoorDenied extends Error {
	constructor(namespace: string, options?: ErrorOptions) {
		super(
			`Your account may not read the Moot of namespace ${namespace}, which says where its door is. ` +
				'Ask the cluster administrator to let you get the Moot there.',
			options
		);
		this.name = 'MootDoorDenied';
	}
}

interface MootObject {
	metadata?: { deletionTimestamp?: string };
	status?: { doorAddress?: string };
}

/** Whether the crew says its namespace has no Moot. A crew that cannot be read, or says nothing, is not "no Moot". */
async function crewHasNoMoot(namespace: string, crew: string): Promise<boolean> {
	try {
		const found = await getCrew(namespace, crew);
		return mootCondition(found.status?.conditions)?.reason === NO_MOOT_REASON;
	} catch {
		return false;
	}
}

/**
 * The address the namespace's Moot publishes for its door, or '' when the namespace has no Moot
 * (the crew says so, or the Moot is not there or is being deleted), so each crew has its own
 * gateway. Three things are errors and never "no Moot", which would send a question to a gateway
 * that is not there: a Moot that has no door address yet, a read that fails, and a read the
 * person's account is refused (MootDoorDenied).
 */
export async function getMootDoorAddress(namespace: string, crew: string): Promise<string> {
	if (await crewHasNoMoot(namespace, crew)) return '';
	let moot: MootObject;
	try {
		moot = (await getCustomObjectsApi().getNamespacedCustomObject({
			group: GROUP,
			version: VERSION,
			namespace,
			plural: 'moots',
			name: MOOT_NAME
		})) as MootObject;
	} catch (err) {
		if (kubeStatus(err) === 404) return '';
		if (isDenied(err)) throw new MootDoorDenied(namespace, { cause: err });
		throw new Error(`the Moot of namespace ${namespace} could not be read`, { cause: err });
	}
	if (moot.metadata?.deletionTimestamp) return '';
	const address = moot.status?.doorAddress ?? '';
	if (address === '') throw new Error(`the Moot of namespace ${namespace} has no door address yet`);
	return address;
}
