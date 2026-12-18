<script lang="ts">
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { refreshTrigger } from '#lib/stores/index.js';
	import { DetailPanel } from '#lib/components/layout/index.js';
	import { StatusBadge, PageTitle } from '#lib/components/common/index.js';
	import { CrewArchetypeDescription } from '#lib/components/resources/index.js';
	import { DetailLoader } from '#lib/client/detailLoader.svelte.js';
	import { crewsOnArchetype } from '#lib/archetype-view.js';
	import { KIND_VIEWS } from '#lib/kind-views.js';
	import type { Crew, CrewArchetype, DeclaredObject } from '#lib/types/kubemoot.js';

	const detail = new DetailLoader<CrewArchetype>('crew archetype');
	let crews = $state<Crew[]>([]);
	let crewsProblem = $state<string | null>(null);

	const name = $derived(page.params.name as string);

	// Who uses the archetype is read apart from the archetype: a person who may not list crews still reads it.
	async function loadCrews() {
		try {
			const res = await fetch(`${resolve('/api/kubemoot/crews')}?namespace=`);
			const data = await res.json();
			if (!res.ok) throw new Error(typeof data?.error === 'string' ? data.error : 'The crews could not be read.');
			crews = data.items ?? [];
			crewsProblem = null;
		} catch (e) {
			crews = [];
			crewsProblem = e instanceof Error ? e.message : 'The crews could not be read.';
		}
	}

	$effect(() => {
		$refreshTrigger;
		void detail.load(resolve('/api/kubemoot/crewarchetypes/[name]', { name }));
		void loadCrews();
	});

	const badge = $derived(detail.resource ? KIND_VIEWS.crewarchetypes.state(detail.resource as unknown as DeclaredObject) : null);
	const users = $derived(
		crewsOnArchetype(name, crews).map((key) => {
			const [namespace, crew] = key.split('/');
			return { label: key, href: `${resolve('/crews/[name]', { name: crew })}?namespace=${namespace}` };
		})
	);
</script>

<DetailPanel route="/crewarchetypes/[name]" title={name} loading={detail.loading} error={detail.error} resource={detail.resource}>
	{#snippet header()}
		<div class="header-content">
			<div class="title-section">
				<span class="kind">Crew archetype</span>
				<PageTitle route="/crewarchetypes/[name]" title={name} />
			</div>
			{#if badge}
				<StatusBadge status={badge.status} label={badge.label} />
			{/if}
		</div>
	{/snippet}

	{#snippet children()}
		{#if detail.resource}
			<CrewArchetypeDescription archetype={detail.resource} crews={users} {crewsProblem} />
		{/if}
	{/snippet}
</DetailPanel>

<style>
	.header-content { display: flex; align-items: flex-start; justify-content: space-between; gap: 1rem; }
	.title-section { display: flex; flex-direction: column; gap: 0.25rem; }
	.kind { font-size: 0.75rem; font-weight: 500; text-transform: uppercase; letter-spacing: 0.05em; color: var(--color-text-muted); }
</style>
