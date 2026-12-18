<script lang="ts">
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { refreshTrigger } from '#lib/stores/index.js';
	import { DetailPanel } from '#lib/components/layout/index.js';
	import { StatusBadge, PageTitle } from '#lib/components/common/index.js';
	import { MootArchetypeDescription } from '#lib/components/resources/index.js';
	import { DetailLoader } from '#lib/client/detailLoader.svelte.js';
	import { mootsOnArchetype } from '#lib/archetype-view.js';
	import { KIND_VIEWS } from '#lib/kind-views.js';
	import type { Moot, MootArchetype, DeclaredObject } from '#lib/types/kubemoot.js';

	const detail = new DetailLoader<MootArchetype>('Moot archetype');
	let moots = $state<Moot[]>([]);
	let mootsProblem = $state<string | null>(null);

	const name = $derived(page.params.name as string);

	// Who uses the archetype is read apart from the archetype: a person who may not list Moots still reads it.
	async function loadMoots() {
		try {
			const res = await fetch(resolve('/api/kubemoot/moots'));
			const data = await res.json();
			if (!res.ok) throw new Error(typeof data?.error === 'string' ? data.error : 'The Moots could not be read.');
			moots = data.items ?? [];
			mootsProblem = null;
		} catch (e) {
			moots = [];
			mootsProblem = e instanceof Error ? e.message : 'The Moots could not be read.';
		}
	}

	$effect(() => {
		$refreshTrigger;
		void detail.load(resolve('/api/kubemoot/mootarchetypes/[name]', { name }));
		void loadMoots();
	});

	const badge = $derived(detail.resource ? KIND_VIEWS.mootarchetypes.state(detail.resource as unknown as DeclaredObject) : null);
	const users = $derived(
		mootsOnArchetype(name, moots).map((moot) => ({ label: moot, href: resolve('/moot/[name]', { name: moot }) }))
	);
</script>

<DetailPanel route="/mootarchetypes/[name]" title={name} loading={detail.loading} error={detail.error} resource={detail.resource}>
	{#snippet header()}
		<div class="header-content">
			<div class="title-section">
				<span class="kind">Moot archetype</span>
				<PageTitle route="/mootarchetypes/[name]" title={name} />
			</div>
			{#if badge}
				<StatusBadge status={badge.status} label={badge.label} />
			{/if}
		</div>
	{/snippet}

	{#snippet children()}
		{#if detail.resource}
			<MootArchetypeDescription archetype={detail.resource} moots={users} {mootsProblem} />
		{/if}
	{/snippet}
</DetailPanel>

<style>
	.header-content { display: flex; align-items: flex-start; justify-content: space-between; gap: 1rem; }
	.title-section { display: flex; flex-direction: column; gap: 0.25rem; }
	.kind { font-size: 0.75rem; font-weight: 500; text-transform: uppercase; letter-spacing: 0.05em; color: var(--color-text-muted); }
</style>
