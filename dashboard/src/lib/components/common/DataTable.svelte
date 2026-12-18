<script lang="ts">
	interface Column {
		key: string;
		label: string;
		mono?: boolean;
	}

	interface Props {
		columns: readonly Column[];
		rows: readonly Record<string, string>[];
		/** What to say when there are no rows. */
		empty?: string;
	}

	let { columns, rows, empty = 'None declared.' }: Props = $props();
</script>

{#if rows.length === 0}
	<p class="none">{empty}</p>
{:else}
	<table class="data-table">
		<thead>
			<tr>{#each columns as c (c.key)}<th>{c.label}</th>{/each}</tr>
		</thead>
		<tbody>
			{#each rows as row, i (i)}
				<tr>{#each columns as c (c.key)}<td class:mono={c.mono}>{row[c.key] ?? ''}</td>{/each}</tr>
			{/each}
		</tbody>
	</table>
{/if}

<style>
	.data-table { width: 100%; border-collapse: collapse; font-size: 0.85rem; }
	th {
		text-align: left;
		padding: 0.4rem 0.6rem;
		color: var(--color-text-muted);
		font-weight: 500;
		font-size: 0.75rem;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		border-bottom: 1px solid var(--color-border);
	}
	td { padding: 0.45rem 0.6rem; border-bottom: 1px solid var(--color-border); vertical-align: top; overflow-wrap: break-word; }
	td :global(code), td.mono { overflow-wrap: anywhere; }
	tr:last-child td { border-bottom: none; }
	.mono { font-family: var(--font-mono); font-size: 0.78rem; }
	.none { margin: 0; font-size: 0.85rem; color: var(--color-text-muted); }
</style>
