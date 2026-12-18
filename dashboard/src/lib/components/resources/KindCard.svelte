<script lang="ts">
	import { badgeReason, factText, type KindView } from '#lib/kind-views.js';
	import type { DeclaredObject } from '#lib/types/kubemoot.js';
	import ResourceCard from './ResourceCard.svelte';

	interface Props {
		resource: DeclaredObject;
		view: KindView;
		href: string;
		showNamespace?: boolean;
		/** Listed under every crew of its Moot: no one crew owns it. */
		shared?: boolean;
	}

	let { resource, view, href, showNamespace = false, shared = false }: Props = $props();

	const badge = $derived(view.state(resource));
	const facts = $derived(view.card(resource));
	const reason = $derived(badgeReason(view, resource));
</script>

<ResourceCard
	name={resource.metadata.name}
	kind={view.label}
	{href}
	status={badge.status}
	statusLabel={badge.label}
	namespace={showNamespace ? resource.metadata.namespace : undefined}
	{shared}
>
	{#snippet children()}
		<div class="info">
			{#each facts as fact (fact.label)}
				<div class="row">
					<span class="label">{fact.label}</span>
					<span class="value" class:mono={fact.mono}>{factText(fact)}</span>
				</div>
			{/each}
		</div>
		{#if reason}<p class="reason">{reason}</p>{/if}
	{/snippet}
</ResourceCard>

<style>
	.info { display: flex; flex-direction: column; gap: 0.35rem; }
	.reason { margin: 0.5rem 0 0; font-size: 0.78rem; color: var(--color-text-muted); }
	.row { display: flex; justify-content: space-between; gap: 1rem; font-size: 0.8rem; }
	.label { color: var(--color-text-muted); flex-shrink: 0; }
	.value { text-align: right; overflow-wrap: break-word; min-width: 0; }
	.value.mono { font-family: var(--font-mono); font-size: 0.75rem; overflow-wrap: anywhere; }
</style>
