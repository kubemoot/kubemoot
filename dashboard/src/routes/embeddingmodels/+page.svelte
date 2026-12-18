<script lang="ts">
	import { CatalogGate } from '#lib/components/common/index.js';
	import { onMount } from 'svelte';
	import { resourceNamespace } from '#lib/stores/index.js';
	import { ResourceList } from '#lib/components/layout/index.js';
	import { EmbeddingModelCard } from '#lib/components/resources/index.js';
	import type { EmbeddingModel } from '#lib/types/kubemoot.js';
	import { LiveList } from '#lib/client/liveList.svelte.js';

	const live = new LiveList<EmbeddingModel>('embeddingmodels');
	onMount(() => {
		live.start($resourceNamespace);
		return () => live.stop();
	});
	$effect(() => {
		live.setNamespace($resourceNamespace);
	});
</script>

<ResourceList route="/embeddingmodels" count={live.items.length} loading={live.loading} error={live.error} errorContext={live.errorContext}>
	{#snippet children()}
		{#each live.items as model (model.metadata.namespace + '/' + model.metadata.name)}
			<EmbeddingModelCard {model} showNamespace={$resourceNamespace === ''} />
		{/each}
	{/snippet}

	{#snippet empty()}
		<CatalogGate plural="embeddingmodels" what="embedding models">
			{#if $resourceNamespace === ''}
				<p>No embedding models found in any namespace.</p>
			{:else}
				<p>No embedding models found in namespace <code>{$resourceNamespace}</code>.</p>
			{/if}
		</CatalogGate>
	{/snippet}
</ResourceList>
