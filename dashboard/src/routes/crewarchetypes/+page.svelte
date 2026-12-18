<script lang="ts">
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { ResourceList } from '#lib/components/layout/index.js';
	import { KindCard } from '#lib/components/resources/index.js';
	import { KIND_VIEWS } from '#lib/kind-views.js';
	import type { DeclaredObject } from '#lib/types/kubemoot.js';
	import { LiveList } from '#lib/client/liveList.svelte.js';

	const view = KIND_VIEWS.crewarchetypes;
	const live = new LiveList<DeclaredObject>('crewarchetypes');
	onMount(() => {
		live.start('');
		return () => live.stop();
	});
</script>

<ResourceList route="/crewarchetypes" count={live.items.length} loading={live.loading} error={live.error}>
	{#snippet children()}
		{#each live.items as item ((item.metadata.namespace ?? '') + '/' + item.metadata.name)}
			<KindCard resource={item} {view} href="{resolve('/crewarchetypes/[name]', { name: item.metadata.name })}" showNamespace={false} />
		{/each}
	{/snippet}

	{#snippet empty()}
		<p>No crew archetypes found.</p>
	{/snippet}
</ResourceList>
