<script lang="ts">
	import { conditionBadge, conditionRows } from '#lib/archetype-view.js';
	import type { Condition } from '#lib/types/kubemoot.js';
	import StatusBadge from './StatusBadge.svelte';

	interface Props {
		conditions: readonly Condition[] | undefined;
	}

	let { conditions }: Props = $props();

	const rows = $derived(conditionRows(conditions));
</script>

{#if rows.length === 0}
	<p class="none">The operator has recorded no conditions.</p>
{:else}
	<ul class="conditions">
		{#each rows as c (c.type)}
			<li>
				<div class="head">
					<span class="type">{c.type}</span>
					<StatusBadge status={conditionBadge(c.status)} label="{c.status}{c.reason ? `: ${c.reason}` : ''}" size="sm" />
				</div>
				{#if c.message}<p class="message">{c.message}</p>{/if}
			</li>
		{/each}
	</ul>
{/if}

<style>
	.conditions { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 0.6rem; }
	.head { display: flex; align-items: center; justify-content: space-between; gap: 0.75rem; }
	.type { font-size: 0.85rem; font-weight: 500; }
	.message { margin: 0.2rem 0 0; font-size: 0.8rem; color: var(--color-text-muted); }
	.none { margin: 0; font-size: 0.85rem; color: var(--color-text-muted); }
</style>
