import { derived, writable } from 'svelte/store';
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

/** The namespace of the resource pages, '' for all namespaces (also before the scope is ready). */
export const resourceNamespace = derived(resourceScope, ($scope) => ($scope.state === 'ready' ? $scope.namespace : ALL_NAMESPACES));
