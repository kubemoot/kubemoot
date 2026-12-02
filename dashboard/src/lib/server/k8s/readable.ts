// What a signed-in person may read of Moots and crews, built namespace by namespace with their own
// token. The dashboard's ServiceAccount only names the candidate namespaces (the ones that hold
// Crews); each is kept when the person's own token may `get` Crews there, and every list below is
// made in one readable namespace at a time, never with a cluster-wide list that a person with
// rights in a single namespace would be refused.

import { callerToken } from '../auth/identity.js';
import { callerNamespaces, scopeItems } from '../scope.js';
import { isDenied, kubeStatus } from './errors.js';
import { mayListAcrossNamespaces, mayListConversations } from './crew-access.js';
import { getMoot, listCrews } from './kubemoot-crds.js';
import { MOOT_NAME } from './moot-door.js';
import { crewEntries } from './nodes.js';
import { compareCodeUnits } from '#lib/text-utils.js';
import { conditionViews, hasNoMoot, type CrewDirectory, type MootEntry, type MootRow } from '#lib/moot-directory.js';
import type { Crew, Moot } from '#lib/types/kubemoot.js';

/** The Crews of each readable namespace; a namespace whose list fails is left out. */
async function crewsByNamespace(namespaces: readonly string[]): Promise<Map<string, Crew[]>> {
	const lists = await Promise.allSettled(namespaces.map((ns) => listCrews(ns)));
	const found = new Map<string, Crew[]>();
	lists.forEach((list, i) => {
		if (list.status === 'fulfilled') found.set(namespaces[i], list.value.items);
	});
	return found;
}

/** The namespaces to read: the person's readable ones, or for an anonymous viewer every namespace that holds a Crew in this instance's scope. */
async function namespacesToRead(): Promise<string[]> {
	const readable = await callerNamespaces();
	if (readable !== null) return [...readable].sort(compareCodeUnits);
	const everyone = await scopeItems((await listCrews('')).items, (c) => c.metadata?.namespace ?? '');
	return [...new Set(everyone.map((c) => c.metadata?.namespace ?? ''))].filter((ns) => ns !== '').sort(compareCodeUnits);
}

/** The readable namespaces that hold at least one Crew, each with its Crews, in namespace order. */
async function readableCrewNamespaces(): Promise<[string, Crew[]][]> {
	const byNamespace = await crewsByNamespace(await namespacesToRead());
	return [...byNamespace].filter(([, crews]) => crews.length > 0);
}

/** One Moot entry of a namespace with its crews, and whether the person may list every caller's conversations there. */
async function mootEntry(namespace: string, crews: Crew[], signedIn: boolean): Promise<MootEntry> {
	return { namespace, noMoot: hasNoMoot(crews), canListAll: signedIn && (await mayListConversations(namespace)) };
}

/**
 * The crews the person may read and the Moot each sits in, for the top-bar selector, and whether
 * they may list across namespaces (the resource pages' "All namespaces"). A namespace
 * that is readable but holds no Crew has no Moot to offer, so it is not listed.
 */
export async function readableDirectory(): Promise<CrewDirectory> {
	const signedIn = callerToken() !== undefined;
	const [filled, listsAcrossNamespaces] = await Promise.all([readableCrewNamespaces(), signedIn ? mayListAcrossNamespaces() : true]);
	const moots = await Promise.all(filled.map(([namespace, crews]) => mootEntry(namespace, crews, signedIn)));
	return {
		crews: crewEntries(filled.flatMap(([, crews]) => crews)),
		moots: moots.toSorted((a, b) => compareCodeUnits(a.namespace, b.namespace)),
		listsAcrossNamespaces
	};
}

const crewNames = (moot: Moot | undefined, fallback: Crew[]): string[] =>
	(moot?.status?.crews?.map((c) => c.name) ?? fallback.map((c) => c.metadata.name)).toSorted(compareCodeUnits);

/** The Moot of one namespace as the page lists it, read with the person's token; a refusal or a failure is a row of its own, never a missing one. */
async function mootRow(namespace: string, crews: Crew[]): Promise<MootRow> {
	const base = { namespace, doorAddress: '', crews: crewNames(undefined, crews), conditions: conditionViews(undefined) };
	if (hasNoMoot(crews)) return { ...base, state: 'none' };
	try {
		const moot = await getMoot(namespace, MOOT_NAME);
		if (moot.metadata?.deletionTimestamp) return { ...base, state: 'none' };
		return { ...base, state: 'found', doorAddress: moot.status?.doorAddress ?? '', crews: crewNames(moot, crews), conditions: conditionViews(moot.status?.conditions) };
	} catch (err) {
		if (kubeStatus(err) === 404) return { ...base, state: 'none' };
		return { ...base, state: isDenied(err) ? 'denied' : 'error' };
	}
}

/**
 * The Moot of each namespace the person may read. A namespace whose crews run on defaults is
 * `none` without asking for a Moot; every other is read with the person's own token.
 */
export async function readableMoots(): Promise<MootRow[]> {
	const rows = await Promise.all((await readableCrewNamespaces()).map(([namespace, crews]) => mootRow(namespace, crews)));
	return rows.sort((a, b) => compareCodeUnits(a.namespace, b.namespace));
}
