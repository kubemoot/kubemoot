<script lang="ts">
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { resourceNamespace } from '#lib/stores/index.js';
	import { ResourceList } from '#lib/components/layout/index.js';
	import { KindCard } from '#lib/components/resources/index.js';
	import { KIND_VIEWS } from '#lib/kind-views.js';
	import type { DeclaredObject } from '#lib/types/kubemoot.js';
	import { LiveList } from '#lib/client/liveList.svelte.js';

	const view = KIND_VIEWS.notificationsinks;
	const live = new LiveList<DeclaredObject>('notificationsinks');
	onMount(() => {
		live.start($resourceNamespace);
		return () => live.stop();
	});
	$effect(() => {
		live.setNamespace($resourceNamespace);
	});
</script>

<ResourceList route="/notificationsinks" count={live.items.length} loading={live.loading} error={live.error}>
	{#snippet children()}
		{#each live.items as item (item.metadata.namespace + '/' + item.metadata.name)}
			<KindCard resource={item} {view} href="{resolve('/notificationsinks/[name]', { name: item.metadata.name })}?namespace={item.metadata.namespace}" showNamespace={$resourceNamespace === ''} />
		{/each}
	{/snippet}

	{#snippet empty()}
		{#if $resourceNamespace === ''}
			<p>No notification sinks found in any namespace.</p>
		{:else}
			<p>No notification sinks found in namespace <code>{$resourceNamespace}</code>.</p>
		{/if}
	{/snippet}
</ResourceList>
