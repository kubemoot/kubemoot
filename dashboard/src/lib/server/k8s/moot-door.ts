// Where a namespace's door is. Every namespace with a crew has a Moot, which has one discussion
// gateway, the Moot's door, and the Moot's status publishes its address.
//
// Like every Kubernetes read the dashboard makes for a signed-in person, the read uses the person's
// own token, so their RBAC decides. A Moot is cluster scoped and people hold no cluster-wide grant on
// moots: the operator's reports API lists the Moots they may see (those whose namespace they may get
// crews in). The door checks the person on every call.

import { isDenied } from './errors.js';
import { mootOfNamespace } from './kubemoot-crds.js';
import type { Moot } from '#lib/types/kubemoot.js';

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

/**
 * The address the namespace's Moot publishes for its door, found among the Moots the person may see
 * (the one whose status.namespace names the namespace). A Moot that is not there, that has no door
 * address yet, a read that fails, and a read the person's account is refused (MootDoorDenied) are all
 * errors: the door is unavailable, and a question is never sent anywhere else.
 */
export async function getMootDoorAddress(namespace: string): Promise<string> {
	let moot: Moot | undefined;
	try {
		moot = await mootOfNamespace(namespace);
	} catch (err) {
		if (isDenied(err)) throw new MootDoorDenied(namespace, { cause: err });
		throw new Error(`the Moot of namespace ${namespace} could not be read`, { cause: err });
	}
	if (!moot) throw new Error(`the namespace ${namespace} has no Moot yet, or none your account may see`);
	const address = moot.status?.doorAddress ?? '';
	if (address === '') throw new Error(`the Moot of namespace ${namespace} has no door address yet`);
	return address;
}
