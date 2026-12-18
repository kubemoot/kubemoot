import { derived, writable } from 'svelte/store';
import type { PageScope } from '#lib/page-definitions.js';
import { namespace as mootNamespace } from './namespace.js';
import { NO_CATALOG, type CatalogAccess } from '#lib/moot-directory.js';
import { ALL_NAMESPACES, LOADING_SCOPE, type ResourceScope } from '#lib/resource-namespace.js';

/** Whether the person may list across namespaces; loaded with the crews and Moots. */
export const canListAcrossNamespaces = writable<boolean>(false);

/** Where the shared catalog lives and which of its kinds the person may list there; loaded with the crews and Moots. */
export const catalogAccess = writable<CatalogAccess>(NO_CATALOG);

/**
 * What the resource pages may list. The layout resolves it (address first) and mounts those pages
 * only once it is ready, so no page lists before the person's rights are known.
 */
export const resourceScope = writable<ResourceScope>(LOADING_SCOPE);

/** The scope of the page on screen; the layout sets it. */
export const activeScope = writable<PageScope>('none');

/**
 * The namespace the pages list: the chosen Moot on a `crew` or `moot` page ('' is all Moots), else the
 * Namespace menu's own choice ('' for all namespaces, also before that scope is ready).
 */
export const resourceNamespace = derived([resourceScope, mootNamespace, activeScope], ([$scope, $moot, $active]) => {
	if ($active === 'crew' || $active === 'moot') return $moot;
	return $scope.state === 'ready' ? $scope.namespace : ALL_NAMESPACES;
});
