<script lang="ts">
	import type { MootArchetype } from '#lib/types/kubemoot.js';
	import ConditionList from '../common/ConditionList.svelte';
	import InfoRow from '../common/InfoRow.svelte';
	import Section from '../common/Section.svelte';
	import UsedBy from './UsedBy.svelte';
	import { recruitScopeText } from '#lib/kind-views.js';

	interface Props {
		archetype: MootArchetype;
		/** The Moots that run on it, as links. */
		moots: readonly { label: string; href: string }[];
		mootsProblem?: string | null;
	}

	let { archetype, moots, mootsProblem = null }: Props = $props();

	const recruit = $derived(archetype.spec?.recruit);
	const files = $derived([...(archetype.status?.files ?? [])].sort((a, b) => a.localeCompare(b)));
</script>

<div class="sections">
	<Section title="Description">
		<p class="text">{archetype.spec?.description || 'This archetype has no description.'}</p>
	</Section>

	<Section title="Recruit">
		{#if recruit}
			<InfoRow label="Crews may recruit" value={recruitScopeText(recruit.scope ?? null)} />
			<InfoRow label="Recruits per thread (max)" value={recruit.maxPerDiscussion ?? 1} />
		{:else}
			<p class="text">Not set: the archetype limits no requests, and only the Moot's own limits and quota bound a thread.</p>
		{/if}
	</Section>

	<Section title="Status">
		<InfoRow label="Valid" value={archetype.status?.valid ? 'Yes' : 'No'} />
		<InfoRow label="Message" value={archetype.status?.message} />
	</Section>

	<Section title="Behavior files ({files.length})">
		{#if files.length === 0}
			<p class="text">No behavior files are resolved for this archetype.</p>
		{:else}
			<ul class="files">
				{#each files as f (f)}<li class="mono">{f}</li>{/each}
			</ul>
		{/if}
	</Section>

	<Section title="Conditions">
		<ConditionList conditions={archetype.status?.conditions} />
	</Section>

	<Section title="Moots on this archetype ({moots.length})">
		<UsedBy items={moots} what="Moots" problem={mootsProblem} />
	</Section>
</div>

<style>
	.sections { display: flex; flex-direction: column; gap: 1.5rem; }
	.text { margin: 0; font-size: 0.85rem; }
	.files { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 0.2rem; }
	.mono { font-family: var(--font-mono); font-size: 0.8rem; }
</style>
