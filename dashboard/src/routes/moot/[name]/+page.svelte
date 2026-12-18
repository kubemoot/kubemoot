<script lang="ts">
	import { errorOnFailure, loadingOnStart } from '#lib/client/refresh-state.js';
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { refreshTrigger } from '#lib/stores/index.js';
	import { DetailPanel } from '#lib/components/layout/index.js';
	import { Section, InfoRow, StatusBadge, PageTitle } from '#lib/components/common/index.js';
	import { conditionViews } from '#lib/moot-directory.js';
	import { allowedCrewArchetypes, mootArchetypeOf } from '#lib/archetype-view.js';
	import type { Moot } from '#lib/types/kubemoot.js';

	let moot = $state<Moot | null>(null);
	let loaded = false;
	let loading = $state(true);
	let error = $state<string | null>(null);

	const name = $derived(page.params.name as string);

	async function fetchMoot() {
		loading = loadingOnStart(loaded);
		error = null;
		try {
			const res = await fetch(resolve('/api/kubemoot/moots/[name]', { name }));
			if (!res.ok) throw new Error('Moot not found, or your account may not read it');
			moot = await res.json();
		} catch (e) {
			error = errorOnFailure(loaded, e, 'Failed to fetch Moot');
		} finally {
			loaded = loaded || error === null;
			loading = false;
		}
	}

	onMount(() => {
		fetchMoot();
	});

	$effect(() => {
		name;
		$refreshTrigger;
		fetchMoot();
	});

	const conditions = $derived(conditionViews(moot?.status?.conditions));
	const ready = $derived(conditions[0].status === 'True');
	const archetype = $derived(moot ? mootArchetypeOf(moot) : null);
	const allowed = $derived(allowedCrewArchetypes(moot?.spec));
</script>

<DetailPanel route="/moot/[name]" title={name} subtitle="Moot" {loading} {error} resource={moot}>
	{#snippet header()}
		<div class="header-content">
			<div class="title-section">
				<span class="kind">Moot</span>
				<PageTitle route="/moot/[name]" title={name} />
			</div>
			{#if moot}
				<StatusBadge status={ready ? 'success' : 'pending'} label={ready ? 'Ready' : 'Not ready'} />
			{/if}
		</div>
	{/snippet}

	{#snippet children()}
		{#if moot}
			<div class="sections">
				<Section title="Door">
					<InfoRow label="Address" value={moot.status?.doorAddress || 'Not published yet'} mono />
					<InfoRow label="Crews" value={(moot.status?.crews ?? []).map((c) => c.name).join(', ') || 'None'} />
				</Section>
				<Section title="Archetypes">
					<InfoRow label="Moot archetype">
						{#snippet children()}
							{#if archetype?.name}
								<a class="mono link" href={resolve('/mootarchetypes/[name]', { name: archetype.name })}>{archetype.name}</a>
							{:else}
								Not resolved yet
							{/if}
						{/snippet}
					</InfoRow>
					<InfoRow label="Named in spec" value={archetype?.named ?? 'None: the install default applies'} mono />
					<InfoRow label="Crew archetypes allowed">
						{#snippet children()}
							{#if allowed.length === 0}
								Any
							{:else}
								{#each allowed as a, i (a)}{i > 0 ? ', ' : ''}<a class="mono link" href={resolve('/crewarchetypes/[name]', { name: a })}>{a}</a>{/each}
							{/if}
						{/snippet}
					</InfoRow>
					{#if archetype?.message}
						<InfoRow label="Archetype resolved" value={archetype.message} />
					{/if}
				</Section>
				<Section title="Conditions">
					{#each conditions as c (c.type)}
						<InfoRow label={c.type} value={c.message ? `${c.status}: ${c.message}` : c.status} />
					{/each}
				</Section>
				<Section title="Metadata" collapsible defaultOpen={false}>
					<InfoRow label="Namespace" value={moot.status?.namespace || 'Not taken yet'} />
					<InfoRow label="Namespace origin" value={moot.status?.namespaceOrigin || 'None'} />
					<InfoRow label="UID" value={moot.metadata.uid} mono />
					<InfoRow label="Created" value={moot.metadata.creationTimestamp} />
				</Section>
			</div>
		{/if}
	{/snippet}
</DetailPanel>

<style>
	.header-content { display: flex; justify-content: space-between; align-items: center; gap: 1rem; flex-wrap: wrap; }
	.title-section { display: flex; flex-direction: column; gap: 0.25rem; min-width: 0; }
	.kind { font-size: 0.75rem; color: var(--color-text-muted); text-transform: uppercase; letter-spacing: 0.05em; }
	.sections { display: flex; flex-direction: column; gap: 1rem; }
	.link { color: var(--color-primary); text-decoration: none; }
	.link:hover { text-decoration: underline; }
	.mono { font-family: var(--font-mono); font-size: 0.8rem; }
</style>
