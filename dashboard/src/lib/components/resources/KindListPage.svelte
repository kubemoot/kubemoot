<script lang="ts">
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { crew, namespace, resourceNamespace } from '#lib/stores/index.js';
	import { inMoot, narrowToCrew, type OwnedObject } from '#lib/crew-narrowing.js';
	import { scopeOfRoute } from '#lib/page-definitions.js';
	import { ResourceList } from '#lib/components/layout/index.js';
	import { KIND_VIEWS, type KindPlural } from '#lib/kind-views.js';
	import type { DeclaredObject } from '#lib/types/kubemoot.js';
	import { LiveList } from '#lib/client/liveList.svelte.js';
	import type { PageRoute } from '#lib/page-definitions.js';
	import KindCard from './KindCard.svelte';

	interface Props {
		/** The kind's plural, which is its API path and its key in KIND_VIEWS. */
		plural: KindPlural;
		/** The list page's route, which has the page's definition. */
		route: PageRoute;
		/** The plural noun the empty state names, such as "bus accesses". */
		noun: string;
		/** One line that says when an object of the kind appears. */
		appears: string;
		/** A kind that belongs to the cluster is listed whatever namespace is chosen. */
		clusterScoped?: boolean;
		/** The crews of the namespace, for a kind a crew owns by naming it (a scheduling policy). */
		ownerCrews?: readonly OwnedObject[];
	}

	let { plural, route, noun, appears, clusterScoped = false, ownerCrews = [] }: Props = $props();

	const view = $derived(KIND_VIEWS[plural]);
	// svelte-ignore state_referenced_locally
	const live = new LiveList<DeclaredObject>(plural);
	// A crew page shows the chosen crew's objects and the shared ones, marked; a Moot page of a cluster-wide
	// kind shows the objects that serve the chosen Moot.
	const shown = $derived(
		scopeOfRoute(route) === 'crew'
			? narrowToCrew(plural, live.items, $crew, { crews: ownerCrews, agents: [] })
			: live.items.filter((item) => inMoot(plural, item, $namespace)).map((item) => ({ item, shared: false }))
	);
	const wide = $derived(clusterScoped || $resourceNamespace === '');

	onMount(() => {
		live.start(clusterScoped ? '' : $resourceNamespace);
		return () => live.stop();
	});
	$effect(() => {
		if (!clusterScoped) live.setNamespace($resourceNamespace);
	});

	function hrefOf(item: DeclaredObject): string {
		const base = resolve(`${route}/[name]` as '/skills/[name]', { name: item.metadata.name });
		return clusterScoped ? base : `${base}?namespace=${item.metadata.namespace}`;
	}
</script>

<ResourceList {route} count={shown.length} loading={live.loading} error={live.error} errorContext={live.errorContext}>
	{#snippet children()}
		{#each shown as { item, shared } ((item.metadata.namespace ?? '') + '/' + item.metadata.name)}
			<KindCard resource={item} {view} href={hrefOf(item)} showNamespace={!clusterScoped && $resourceNamespace === ''} {shared} />
		{/each}
	{/snippet}

	{#snippet empty()}
		<p>
			{#if clusterScoped}
				No {noun} found.
			{:else if wide}
				No {noun} found in any namespace.
			{:else}
				No {noun} found in namespace <code>{$resourceNamespace}</code>.
			{/if}
			{appears}
		</p>
	{/snippet}
</ResourceList>
