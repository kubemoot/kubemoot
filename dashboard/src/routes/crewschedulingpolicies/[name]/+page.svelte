<script lang="ts">
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { namespace, refreshTrigger } from '#lib/stores/index.js';
	import { DetailPanel } from '#lib/components/layout/index.js';
	import { StatusBadge, PageTitle } from '#lib/components/common/index.js';
	import { KindDescription } from '#lib/components/resources/index.js';
	import { DetailLoader } from '#lib/client/detailLoader.svelte.js';
	import { KIND_VIEWS } from '#lib/kind-views.js';
	import type { DeclaredObject } from '#lib/types/kubemoot.js';

	const view = KIND_VIEWS.crewschedulingpolicies;
	const detail = new DetailLoader<DeclaredObject>('scheduling policy');

	const name = $derived(page.params.name as string);
	const ns = $derived(page.url.searchParams.get('namespace') || $namespace);

	$effect(() => {
		ns;
		$refreshTrigger;
		void detail.load(`${resolve('/api/kubemoot/crewschedulingpolicies/[name]', { name })}?namespace=${ns}`);
	});

	const badge = $derived(detail.resource ? view.state(detail.resource) : null);
</script>

<DetailPanel route="/crewschedulingpolicies/[name]" title={name} loading={detail.loading} error={detail.error} resource={detail.resource}>
	{#snippet header()}
		<div class="header-content">
			<div class="title-section">
				<span class="kind">Scheduling policy</span>
				<PageTitle route="/crewschedulingpolicies/[name]" title={name} />
			</div>
			{#if badge}
				<StatusBadge status={badge.status} label={badge.label} />
			{/if}
		</div>
	{/snippet}

	{#snippet children()}
		{#if detail.resource}
			<KindDescription resource={detail.resource} {view} />
		{/if}
	{/snippet}
</DetailPanel>

<style>
	.header-content { display: flex; align-items: flex-start; justify-content: space-between; gap: 1rem; }
	.title-section { display: flex; flex-direction: column; gap: 0.25rem; }
	.kind { font-size: 0.75rem; font-weight: 500; text-transform: uppercase; letter-spacing: 0.05em; color: var(--color-text-muted); }
</style>
