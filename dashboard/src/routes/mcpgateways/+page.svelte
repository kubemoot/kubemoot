<script lang="ts">
	import { onMount } from 'svelte';
	import { resourceNamespace } from '#lib/stores/index.js';
	import { ResourceList } from '#lib/components/layout/index.js';
	import { MCPGatewayCard } from '#lib/components/resources/index.js';
	import type { MCPGateway } from '#lib/types/kubemoot.js';
	import { LiveList } from '#lib/client/liveList.svelte.js';

	const live = new LiveList<MCPGateway>('mcpgateways');
	onMount(() => {
		live.start($resourceNamespace);
		return () => live.stop();
	});
	$effect(() => {
		live.setNamespace($resourceNamespace);
	});
</script>

<ResourceList route="/mcpgateways" count={live.items.length} loading={live.loading} error={live.error} errorContext={live.errorContext}>
	{#snippet children()}
		{#each live.items as gateway (gateway.metadata.namespace + '/' + gateway.metadata.name)}
			<MCPGatewayCard {gateway} showNamespace={$resourceNamespace === ''} />
		{/each}
	{/snippet}

	{#snippet empty()}
		<p>No MCP gateways found{$resourceNamespace ? ` in namespace ${$resourceNamespace}` : ''}.</p>
	{/snippet}
</ResourceList>
