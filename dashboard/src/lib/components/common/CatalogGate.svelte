<script lang="ts">
	import type { Snippet } from 'svelte';
	import { canListAcrossNamespaces, catalogAccess } from '#lib/stores/index.js';
	import { catalogUnreadable, catalogUnreadableMessage } from '#lib/resource-namespace.js';

	interface Props {
		/** The catalog kind of the page, as its route names it ("models"). */
		plural: string;
		/** The kind in words, for the message ("embedding models"). */
		what: string;
		/** What an empty list says when the person may read the catalog. */
		children: Snippet;
	}

	let { plural, what, children }: Props = $props();

	const hidden = $derived(catalogUnreadable(plural, $canListAcrossNamespaces, $catalogAccess));
</script>

{#if hidden}
	<p>{catalogUnreadableMessage(what)}</p>
{:else}
	{@render children()}
{/if}
