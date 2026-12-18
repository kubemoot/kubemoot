<script lang="ts">
	import { onMount } from 'svelte';
	import { resourceNamespace } from '#lib/stores/index.js';
	import { ResourceList } from '#lib/components/layout/index.js';
	import { RAGSourceCard } from '#lib/components/resources/index.js';
	import type { RAGSource } from '#lib/types/kubemoot.js';
	import { LiveList } from '#lib/client/liveList.svelte.js';

	const live = new LiveList<RAGSource>('ragsources');
	onMount(() => {
		live.start($resourceNamespace);
		return () => live.stop();
	});
	$effect(() => {
		live.setNamespace($resourceNamespace);
	});
</script>

<ResourceList route="/ragsources" count={live.items.length} loading={live.loading} error={live.error} errorContext={live.errorContext}>
	{#snippet children()}
		{#each live.items as source (source.metadata.namespace + '/' + source.metadata.name)}
			<RAGSourceCard {source} showNamespace={$resourceNamespace === ''} />
		{/each}
	{/snippet}

	{#snippet empty()}
		{#if $resourceNamespace === ''}
			<p>No RAG sources found in any namespace.</p>
		{:else}
			<p>No RAG sources found in namespace <code>{$resourceNamespace}</code>.</p>
		{/if}
	{/snippet}
</ResourceList>
