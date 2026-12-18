<script lang="ts">
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { resourceNamespace } from '#lib/stores/index.js';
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
	}

	let { plural, route, noun, appears, clusterScoped = false }: Props = $props();

	const view = $derived(KIND_VIEWS[plural]);
	// svelte-ignore state_referenced_locally
	const live = new LiveList<DeclaredObject>(plural);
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

<ResourceList {route} count={live.items.length} loading={live.loading} error={live.error} errorContext={live.errorContext}>
	{#snippet children()}
		{#each live.items as item ((item.metadata.namespace ?? '') + '/' + item.metadata.name)}
			<KindCard resource={item} {view} href={hrefOf(item)} showNamespace={!clusterScoped && $resourceNamespace === ''} />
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
