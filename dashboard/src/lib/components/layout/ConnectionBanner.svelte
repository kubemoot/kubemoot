<script lang="ts">
	import ErrorReport from '#lib/components/common/ErrorReport.svelte';
	import { connectionLost } from '#lib/stores/connection.js';
</script>

{#if $connectionLost}
	<div class="banner" role="alert">
		<ErrorReport
			always
			network
			message="Connection to the dashboard server lost"
			method={$connectionLost.method}
			path={$connectionLost.path}
		/>
	</div>
{/if}

<style>
	.banner {
		padding: 0.5rem 1rem;
		background: var(--color-bg-tertiary);
		color: var(--color-error);
		border-bottom: 1px solid var(--color-error);
		font-size: 0.85rem;
	}
</style>
