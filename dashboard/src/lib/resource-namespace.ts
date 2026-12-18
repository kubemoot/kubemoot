// The namespace filter of the resource pages (MCP servers, Models, Model servers, Embedding
// models, Prompt modules, RAG sources, MCP gateways, catalogs, quality policies, reports and
// the fitness pages). The top bar's Moot and crew selector governs crews and conversations only;
// these kinds belong to no one Moot, so each page keeps its own namespace choice: "All namespaces"
// when the person may list across namespaces, plus each namespace they may read. The choice lives
// in the address (?namespace=), as it did before the Moot selector.

/** The listing of every namespace at once; the empty namespace of the API. */
export const ALL_NAMESPACES = '';

const PARAM = 'namespace';

/** What the menu offers a person and what the resource pages may call. */
export interface ResourceChoices {
	/** The namespaces the person may read, in the order to list them. */
	readable: readonly string[];
	/** The person may list across namespaces, so "All namespaces" is a call that works. */
	canListAll: boolean;
	/**
	 * The operator's namespace, when this page's kind is part of the shared catalog and the person may
	 * list that kind there; null on every other page and for a person who may not.
	 */
	catalog?: string | null;
}

/** The kinds of the shared catalog: they live in the operator's namespace and belong to no crew. */
export const CATALOG_PLURALS: readonly string[] = ['models', 'modelservers', 'embeddingmodels', 'mcpcatalogs'];

/** The catalog namespace of a page: the operator's namespace when the page's kind is a catalog kind the person may list there. */
export function catalogFor(routeId: string | null, access: { namespace: string; kinds: readonly string[] }): string | null {
	const section = (routeId ?? '').split('/').find((s) => s !== '');
	return access.namespace !== '' && section !== undefined && access.kinds.includes(section) ? access.namespace : null;
}

/** The scope of the resource pages: not yet known, nothing the person may list, or a namespace ('' is all). */
export type ResourceScope = { state: 'loading' } | { state: 'none' } | { state: 'ready'; namespace: string };

export const LOADING_SCOPE: ResourceScope = { state: 'loading' };

/** Whether two scopes are the same. */
export function sameScope(a: ResourceScope, b: ResourceScope): boolean {
	return a.state === b.state && (a.state !== 'ready' || (b.state === 'ready' && a.namespace === b.namespace));
}

/** Whether a person's access leaves a catalog kind unreadable everywhere: no list across namespaces and no list in the catalog's namespace. */
export function catalogUnreadable(plural: string, canListAll: boolean, access: { kinds: readonly string[] }): boolean {
	return !canListAll && !access.kinds.includes(plural);
}

/** The message a catalog page shows a person who may not read it; `what` is the plural in words ("models"). */
export function catalogUnreadableMessage(what: string): string {
	return `The shared catalog of ${what} is not readable with your access.`;
}

/**
 * The namespace a person gets with no choice made: All when they may list across namespaces, else the
 * catalog's namespace on a catalog page (that is where the catalog lives), else their first readable one.
 */
export function defaultNamespace(choices: ResourceChoices): string | null {
	if (choices.canListAll) return ALL_NAMESPACES;
	return choices.catalog || (choices.readable.at(0) ?? null);
}

function offered(namespace: string, choices: ResourceChoices): boolean {
	if (namespace === ALL_NAMESPACES) return choices.canListAll;
	return choices.canListAll || choices.readable.includes(namespace) || namespace === choices.catalog;
}

/** The namespace named in the address, or null when it names none. */
export function namespaceInAddress(search: string): string | null {
	return new URLSearchParams(search).get(PARAM) || null;
}

/**
 * The scope for a page: the address wins, else the choice the person made on another resource
 * page (`remembered`, null when none), else the default. A choice the person may not call (All
 * for a person who may not list across namespaces, a namespace they may not read) gives way to the
 * default, so no call is made that would be refused.
 */
export function resolveResourceScope(search: string, remembered: string | null, choices: ResourceChoices): ResourceScope {
	const fallback = defaultNamespace(choices);
	if (fallback === null) return { state: 'none' };
	const wanted = namespaceInAddress(search) ?? remembered;
	const namespace = wanted !== null && offered(wanted, choices) ? wanted : fallback;
	return { state: 'ready', namespace };
}

/** A copy of the query with the namespace written in; All is no parameter, and other parameters stay. */
export function withResourceNamespace(search: string, namespace: string): URLSearchParams {
	const next = new URLSearchParams(search);
	next.delete(PARAM);
	if (namespace !== ALL_NAMESPACES) next.set(PARAM, namespace);
	return next;
}

/** The namespaces the menu lists after "All namespaces": the readable ones, plus a chosen one the person may call but is not among them. */
export function menuNamespaces(choices: ResourceChoices, chosen: string): string[] {
	const names = [...choices.readable];
	if (choices.catalog && !names.includes(choices.catalog)) names.push(choices.catalog);
	if (chosen !== ALL_NAMESPACES && !names.includes(chosen)) names.push(chosen);
	return names;
}

const RESOURCE_SECTIONS = new Set([
	'mcpservers',
	'models',
	'modelservers',
	'embeddingmodels',
	'promptmodules',
	'ragsources',
	'mcpgateways',
	'mcpcatalogs',
	'mcpqualitypolicies',
	'mcpreports',
	'crewfitnesses',
	'crewfitnesssuites',
	'fitness',
	'skills',
	'recruitments',
	'crewschedulingpolicies',
	'notificationsinks',
	'rerankmodels'
]);

/** Whether a route is the list page of a namespaced resource kind, which has the namespace menu in place of the Moot selector. */
export function showsNamespaceMenu(routeId: string | null): boolean {
	if (routeId === null) return false;
	const parts = routeId.split('/').filter((s) => s !== '');
	return parts.length === 1 && RESOURCE_SECTIONS.has(parts[0]);
}
