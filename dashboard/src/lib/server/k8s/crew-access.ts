// What a signed-in person may read of the crews, asked of the API server with their own token.
//
// The live feed is read with the dashboard's own connection, which the bus cannot tie to a person.
// So that the person's RBAC still decides, each namespace that holds Crews is
// checked with a SelfSubjectAccessReview for `get crews` in that namespace, never a cluster-wide
// list of the person's: a person with rights in one namespace sees that namespace's conversations
// and no other.

import { getAuthorizationApi, getServiceAccountCustomObjectsApi } from './client.js';
import { crewNamespaceDiscovery } from '../mode.js';
import { GROUP, VERSION } from './kubemoot-crds.js';

const WARN_EVERY_MS = 60_000;
const lastWarned = new Map<string, number>();

/** Warns at most once a minute per message, so a failing review does not flood the log. */
export function warnLimited(message: string): void {
	const now = Date.now();
	if (now - (lastWarned.get(message) ?? -WARN_EVERY_MS) < WARN_EVERY_MS) return;
	lastWarned.set(message, now);
	console.warn(message);
}

/** How many namespaces are reviewed at once. */
export const REVIEW_CONCURRENCY = 8;

type CrewList = { items?: { metadata?: { namespace?: string } }[] };

const CREWS_REF = { group: GROUP, version: VERSION, plural: 'crews' };

function namespacesOf(list: CrewList): string[] {
	const names = new Set<string>();
	for (const item of list.items ?? []) {
		if (item.metadata?.namespace) names.add(item.metadata.namespace);
	}
	return [...names];
}

/** The namespaces that hold a Crew, listed with the dashboard's ServiceAccount; only when the chart granted it. */
async function listedNamespaces(): Promise<string[]> {
	if (!crewNamespaceDiscovery()) return [];
	return namespacesOf((await getServiceAccountCustomObjectsApi().listClusterCustomObject(CREWS_REF)) as CrewList);
}

/**
 * The namespaces to review for a person: those that hold a Crew, listed with the dashboard's
 * ServiceAccount when the chart lets it (the dashboard's NATS credential is the observer, which
 * reads no stored data, so the bus names no namespaces). It says where to look, not what a person
 * may see: every namespace is reviewed with the person's token afterwards. A source that fails
 * adds nothing, so with none the answer is empty and the views show nothing.
 */
export async function crewNamespaces(): Promise<string[]> {
	try {
		return await listedNamespaces();
	} catch (err) {
		warnLimited(`A source of crew namespaces failed: ${errorClass(err)}`);
		return [];
	}
}

/** What went wrong, by class and message only: an error never carries the token. */
export function errorClass(err: unknown): string {
	return err instanceof Error ? `${err.name}: ${err.message}` : 'unknown error';
}

/** One SelfSubjectAccessReview with the person's own token; a review that cannot be made, or an answer that is not a plain yes, is no. */
async function mayDo(attributes: { namespace: string; verb: string; resource: string; subresource?: string }): Promise<boolean> {
	try {
		const review = await getAuthorizationApi().createSelfSubjectAccessReview({
			body: { spec: { resourceAttributes: { group: GROUP, ...attributes } } }
		});
		return review.status?.allowed === true;
	} catch (err) {
		warnLimited(`A review of access to ${attributes.resource} could not be made: ${errorClass(err)}`);
		return false;
	}
}

/**
 * Whether the signed-in person may `get` Crews in the namespace, by a SelfSubjectAccessReview with
 * their own token. A review that cannot be made, or an answer that is not a plain yes, is no.
 */
export function mayGetCrews(namespace: string): Promise<boolean> {
	return mayDo({ namespace, verb: 'get', resource: 'crews' });
}

/**
 * Whether the signed-in person may `list` `crews/conversations` in the namespace: the right to
 * read every caller's conversations, which the door then audits with a reason. It decides only
 * whether the dashboard offers the view; the door checks the right again on every call.
 */
export function mayListConversations(namespace: string): Promise<boolean> {
	return mayDo({ namespace, verb: 'list', resource: 'crews', subresource: 'conversations' });
}

/**
 * Whether the signed-in person may `list` Crews across namespaces (a review with no namespace).
 * The resource pages offer "All namespaces" only on a yes (the chart's `kubemoot-viewer` role grants
 * every Kubemoot kind together, so Crews stand for them all), so a person with rights in one
 * namespace is never sent a cluster-wide list that would be refused.
 */
export function mayListAcrossNamespaces(): Promise<boolean> {
	return mayDo({ namespace: '', verb: 'list', resource: 'crews' });
}

/**
 * Whether the signed-in person may `list` one kind of Kubemoot resource in a namespace. The shared
 * catalog (models, model servers, embedding models, MCP catalogs) lives in the operator's namespace,
 * where the chart's catalog-reader role may grant it to every signed-in person.
 */
export function mayListKind(namespace: string, plural: string): Promise<boolean> {
	return mayDo({ namespace, verb: 'list', resource: plural });
}

/** The namespaces of `candidates` where the signed-in person may get Crews, a few reviews at a time. */
export async function readableNamespaces(candidates: string[]): Promise<Set<string>> {
	const allowed = new Set<string>();
	const queue = [...candidates];
	const worker = async (): Promise<void> => {
		for (let ns = queue.shift(); ns !== undefined; ns = queue.shift()) {
			if (await mayGetCrews(ns)) allowed.add(ns);
		}
	};
	await Promise.all(Array.from({ length: Math.min(REVIEW_CONCURRENCY, queue.length) }, worker));
	return allowed;
}
