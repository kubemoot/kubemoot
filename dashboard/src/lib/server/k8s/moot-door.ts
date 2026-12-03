// Where a namespace's door is. Every namespace with a crew has a Moot, which has one discussion
// gateway, the Moot's door, and the Moot's status publishes its address.
//
// Like every Kubernetes read the dashboard makes for a signed-in person, the read uses the person's
// own token, so their RBAC decides; the dashboard's ServiceAccount holds no right to read Moots.
// The person must be allowed to get the Moot, and is told so when they are not. The door checks
// the person on every call.

import { getCustomObjectsApi } from './client.js';
import { isDenied, kubeStatus } from './errors.js';
import { GROUP, VERSION } from './kubemoot-crds.js';

/** The one name a Moot may have: a namespace holds at most one. */
export const MOOT_NAME = 'moot';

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
	status?: { doorAddress?: string };
}

/**
 * The address the namespace's Moot publishes for its door. A Moot that is not there, that has no
 * door address yet, a read that fails, and a read the person's account is refused (MootDoorDenied)
 * are all errors: the door is unavailable, and a question is never sent anywhere else.
 */
export async function getMootDoorAddress(namespace: string): Promise<string> {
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
		if (kubeStatus(err) === 404) throw new Error(`the namespace ${namespace} has no Moot yet`, { cause: err });
		if (isDenied(err)) throw new MootDoorDenied(namespace, { cause: err });
		throw new Error(`the Moot of namespace ${namespace} could not be read`, { cause: err });
	}
	const address = moot.status?.doorAddress ?? '';
	if (address === '') throw new Error(`the Moot of namespace ${namespace} has no door address yet`);
	return address;
}
