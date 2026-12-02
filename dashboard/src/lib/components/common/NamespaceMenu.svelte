<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { resourceScope } from '#lib/stores/index.js';
	import {
		ALL_NAMESPACES,
		menuNamespaces,
		namespaceInAddress,
		resolveResourceScope,
		sameScope,
		withResourceNamespace,
		type ResourceChoices,
		type ResourceScope
	} from '#lib/resource-namespace.js';

	interface Props {
		/** The namespaces the person may read. */
		readable: string[];
		/** The person may list across namespaces. */
		canListAll: boolean;
		/** The operator's namespace, on a catalog page whose kind the person may list there. */
		catalog?: string | null;
		loading?: boolean;
	}

	let { readable, canListAll, catalog = null, loading = false }: Props = $props();

	const choices = $derived<ResourceChoices>({ readable, canListAll, catalog });
	const chosen = $derived(readyNamespace($resourceScope) ?? ALL_NAMESPACES);

	function readyNamespace(scope: ResourceScope): string | null {
		return scope.state === 'ready' ? scope.namespace : null;
	}

	// The address decides first, else the choice made on another resource page; a choice the person
	// may not call gives way to the default (All, or their first readable namespace). The address
	// follows the choice, so a link reproduces it.
	// Same rule as MootSelector (the address decides, then the person's own choice), but the address
	// is read again whenever it changes, because these pages are reached by link from one another.
	// An address that has not changed since the last look is not asked again: the choice just made
	// by the person is newer than it.
	let lastSearch: string | null = null;
	let lastPath: string | null = null;
	$effect(() => {
		if (loading) return;
		// A person who may list only the catalog's namespace and their own lands on a catalog page in the
		// catalog's namespace, not in the crew namespace remembered from another page.
		const keep = page.url.pathname === lastPath || !catalog || canListAll;
		lastPath = page.url.pathname;
		const remembered = keep ? readyNamespace($resourceScope) : null;
		const search = page.url.search;
		const addressChanged = search !== lastSearch;
		lastSearch = search;
		const next = resolveResourceScope(addressChanged ? search : '', remembered, choices);
		if (!sameScope(next, $resourceScope)) resourceScope.set(next);
		const inAddress = namespaceInAddress(search);
		if (next.state === 'ready' && (inAddress ?? ALL_NAMESPACES) !== next.namespace) {
			void goto(`${page.url.pathname}?${withResourceNamespace(search, next.namespace)}`, { replaceState: true });
		}
	});

	function choose(event: Event) {
		const value = (event.currentTarget as HTMLSelectElement).value;
		resourceScope.set({ state: 'ready', namespace: value });
		void goto(`${page.url.pathname}?${withResourceNamespace(page.url.search, value)}`, { replaceState: true });
	}
</script>

<div class="selector">
	{#if loading}
		<span class="loading">Loading...</span>
	{:else if $resourceScope.state === 'none'}
		<span class="loading">No namespace you may read</span>
	{:else}
		<label for="namespace-select">Namespace:</label>
		<select id="namespace-select" value={chosen} onchange={choose}>
			{#if canListAll}
				<option value={ALL_NAMESPACES}>All namespaces</option>
			{/if}
			{#each menuNamespaces(choices, chosen) as ns (ns)}
				<option value={ns}>{ns}</option>
			{/each}
		</select>
	{/if}
</div>

<style>
	.selector {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		min-width: 0;
	}

	label {
		font-size: 0.8rem;
		color: var(--color-text-muted);
		white-space: nowrap;
	}

	select {
		background-color: var(--color-bg-secondary);
		color: var(--color-text);
		border: 1px solid var(--color-border);
		border-radius: 0.375rem;
		padding: 0.375rem 2rem 0.375rem 0.75rem;
		font-size: 0.8rem;
		cursor: pointer;
		appearance: none;
		background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='12' height='12' viewBox='0 0 24 24' fill='none' stroke='%2394a3b8' stroke-width='2'%3E%3Cpolyline points='6 9 12 15 18 9'%3E%3C/polyline%3E%3C/svg%3E");
		background-repeat: no-repeat;
		background-position: right 0.5rem center;
		min-width: 120px;
		max-width: 16rem;
		text-overflow: ellipsis;
	}

	select:hover,
	select:focus {
		border-color: var(--color-primary);
	}

	.loading {
		font-size: 0.8rem;
		color: var(--color-text-muted);
	}
</style>
