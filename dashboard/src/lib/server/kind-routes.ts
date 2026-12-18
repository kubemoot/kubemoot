// The two API handlers every read-only kind page uses: list and get one. Each kind's route files are two
// lines that name the kind, so the guards (scope, caller's rights, failures as words) are written once.

import { jsonError } from '#lib/server/json-error.js';
import { kubeFailure, kubeStatus } from '#lib/server/k8s/errors.js';
import { CLUSTER_SCOPED } from '#lib/server/k8s/cluster-scoped.js';
import { getKind, KUBEMOOT_CRDS, listKind } from '#lib/server/k8s/kubemoot-crds.js';
import { guardNamespace, scopeKindFor, scopeList } from '#lib/server/scope.js';

type Plural = keyof typeof KUBEMOOT_CRDS;

/** The kind in words for an error message ("embedding model"). */
function wording(plural: Plural): string {
	return KUBEMOOT_CRDS[plural].kind.replaceAll(/([a-z])([A-Z])/g, '$1 $2').toLowerCase();
}

interface ListEvent {
	url: URL;
}

interface GetEvent {
	url: URL;
	params: { name?: string };
}

/** GET /api/kubemoot/<plural>?namespace=: the objects of one namespace, or of every namespace with none named. */
export function listHandler(plural: Plural): (event: ListEvent) => Promise<Response> {
	return async ({ url }) => {
		const namespace = url.searchParams.get('namespace') ?? '';
		try {
			if (CLUSTER_SCOPED.has(plural)) return Response.json(await listKind(plural, ''));
			return Response.json(await scopeList(namespace, (ns) => listKind<{ metadata?: { namespace?: string } }>(plural, ns), scopeKindFor(plural)));
		} catch (e) {
			return kubeFailure(e, `Failed to list ${wording(plural)}s`);
		}
	};
}

/** GET /api/kubemoot/<plural>/<name>?namespace=: one object. */
export function getHandler(plural: Plural): (event: GetEvent) => Promise<Response> {
	return async ({ url, params }) => {
		const namespace = url.searchParams.get('namespace') || 'kubemoot';
		const name = params.name ?? '';
		if (name === '') return Response.json({ error: 'name is required' }, { status: 400 });
		if (!CLUSTER_SCOPED.has(plural)) {
			const denied = await guardNamespace(namespace, scopeKindFor(plural));
			if (denied) return denied;
		}
		try {
			return Response.json(await getKind(plural, namespace, name));
		} catch (e) {
			// A missing object is a 404 a page can say plainly, not a server error.
			if (kubeStatus(e) === 404) return jsonError(404, e instanceof Error ? e.message : `The ${wording(plural)} was not found`);
			return kubeFailure(e, `Failed to get ${wording(plural)}`);
		}
	};
}
