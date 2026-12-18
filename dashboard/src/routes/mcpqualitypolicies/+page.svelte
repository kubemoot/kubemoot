<script lang="ts">
	import { onMount } from 'svelte';
	import { resourceNamespace } from '#lib/stores/index.js';
	import { ResourceList } from '#lib/components/layout/index.js';
	import { MCPQualityPolicyCard } from '#lib/components/resources/index.js';
	import type { MCPQualityPolicy } from '#lib/types/kubemoot.js';
	import { LiveList } from '#lib/client/liveList.svelte.js';

	const live = new LiveList<MCPQualityPolicy>('mcpqualitypolicies');
	onMount(() => {
		live.start($resourceNamespace);
		return () => live.stop();
	});
	$effect(() => {
		live.setNamespace($resourceNamespace);
	});
</script>

<ResourceList route="/mcpqualitypolicies" count={live.items.length} loading={live.loading} error={live.error} errorContext={live.errorContext}>
	{#snippet children()}
		{#each live.items as policy (policy.metadata.namespace + '/' + policy.metadata.name)}
			<MCPQualityPolicyCard {policy} showNamespace={$resourceNamespace === ''} />
		{/each}
	{/snippet}

	{#snippet empty()}
		<p>No MCP quality policies found{$resourceNamespace ? ` in namespace ${$resourceNamespace}` : ''}.</p>
	{/snippet}
</ResourceList>
