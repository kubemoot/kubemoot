<script lang="ts">
	interface Item {
		label: string;
		href: string;
	}

	interface Props {
		items: readonly Item[];
		/** What the list holds, for the empty message ("crews"). */
		what: string;
		/** The list could not be read; says why. */
		problem?: string | null;
		/** The sentence when the list is empty; the default is the archetype's. */
		empty?: string;
	}

	let { items, what, problem = null, empty = undefined }: Props = $props();
</script>

{#if problem}
	<p class="note">{problem}</p>
{:else if items.length === 0}
	<p class="note">{empty ?? `No ${what} run on this archetype that you may see.`}</p>
{:else}
	<ul class="used-by">
		{#each items as item (item.href)}
			<li><a class="mono" href={item.href}>{item.label}</a></li>
		{/each}
	</ul>
{/if}

<style>
	.used-by { list-style: none; margin: 0; padding: 0; display: flex; flex-wrap: wrap; gap: 0.4rem 1rem; }
	a { color: var(--color-primary); text-decoration: none; }
	a:hover { text-decoration: underline; }
	.mono { font-family: var(--font-mono); font-size: 0.8rem; }
	.note { margin: 0; font-size: 0.85rem; color: var(--color-text-muted); }
</style>
