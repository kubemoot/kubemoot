<script lang="ts">
	import { onMount } from 'svelte';
	import { resourceNamespace } from '#lib/stores/index.js';
	import { ResourceList } from '#lib/components/layout/index.js';
	import { MCPServerCard } from '#lib/components/resources/index.js';
	import type { MCPServer } from '#lib/types/kubemoot.js';
	import { LiveList } from '#lib/client/liveList.svelte.js';

	const live = new LiveList<MCPServer>('mcpservers');
	onMount(() => {
		live.start($resourceNamespace);
		return () => live.stop();
	});
	$effect(() => {
		live.setNamespace($resourceNamespace);
	});
</script>

<ResourceList route="/mcpservers" count={live.items.length} loading={live.loading} error={live.error} errorContext={live.errorContext}>
	{#snippet children()}
		{#each live.items as server (server.metadata.namespace + '/' + server.metadata.name)}
			<MCPServerCard {server} showNamespace={$resourceNamespace === ''} />
		{/each}
	{/snippet}

	{#snippet empty()}
		{#if $resourceNamespace === ''}
			<p>No MCP servers found in any namespace.</p>
		{:else}
			<p>No MCP servers found in namespace <code>{$resourceNamespace}</code>.</p>
		{/if}
	{/snippet}
</ResourceList>
