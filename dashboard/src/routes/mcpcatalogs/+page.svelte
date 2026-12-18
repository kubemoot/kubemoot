<script lang="ts">
	import { CatalogGate } from '#lib/components/common/index.js';
	import { onMount } from 'svelte';
	import { resourceNamespace } from '#lib/stores/index.js';
	import { ResourceList } from '#lib/components/layout/index.js';
	import { MCPCatalogCard } from '#lib/components/resources/index.js';
	import type { MCPCatalog } from '#lib/types/kubemoot.js';
	import { LiveList } from '#lib/client/liveList.svelte.js';

	const live = new LiveList<MCPCatalog>('mcpcatalogs');
	onMount(() => {
		live.start($resourceNamespace);
		return () => live.stop();
	});
	$effect(() => {
		live.setNamespace($resourceNamespace);
	});
</script>

<ResourceList route="/mcpcatalogs" count={live.items.length} loading={live.loading} error={live.error} errorContext={live.errorContext}>
	{#snippet children()}
		{#each live.items as catalog (catalog.metadata.namespace + '/' + catalog.metadata.name)}
			<MCPCatalogCard {catalog} showNamespace={$resourceNamespace === ''} />
		{/each}
	{/snippet}

	{#snippet empty()}
		<CatalogGate plural="mcpcatalogs" what="MCP catalogs">
				<p>No MCP catalogs found{$resourceNamespace ? ` in namespace ${$resourceNamespace}` : ''}.</p>
		</CatalogGate>
	{/snippet}
</ResourceList>
