<script lang="ts">
	import { factText, type KindView } from '#lib/kind-views.js';
	import type { DeclaredObject } from '#lib/types/kubemoot.js';
	import ConditionList from '../common/ConditionList.svelte';
	import InfoRow from '../common/InfoRow.svelte';
	import Markdown from '../common/Markdown.svelte';
	import Section from '../common/Section.svelte';

	interface Props {
		resource: DeclaredObject;
		view: KindView;
	}

	let { resource, view }: Props = $props();

	const spec = $derived(view.spec(resource));
	const status = $derived(view.status(resource));
	const text = $derived(view.text?.(resource) ?? null);
</script>

<div class="sections">
	<Section title="Spec">
		{#each spec as fact (fact.label)}
			<InfoRow label={fact.label} value={factText(fact)} mono={fact.mono} />
		{/each}
	</Section>

	<Section title="Status">
		{#each status as fact (fact.label)}
			<InfoRow label={fact.label} value={factText(fact)} mono={fact.mono} />
		{/each}
	</Section>

	{#if text}
		<Section title={text.title}>
			<Markdown source={text.markdown} />
		</Section>
	{/if}

	{#if resource.status?.conditions}
		<Section title="Conditions">
			<ConditionList conditions={resource.status.conditions} />
		</Section>
	{/if}

	<Section title="Metadata" collapsible defaultOpen={false}>
		{#if resource.metadata.namespace}<InfoRow label="Namespace" value={resource.metadata.namespace} />{/if}
		<InfoRow label="UID" value={resource.metadata.uid} mono />
		<InfoRow label="Created" value={resource.metadata.creationTimestamp} />
	</Section>
</div>

<style>
	.sections { display: flex; flex-direction: column; gap: 1.5rem; }
</style>
