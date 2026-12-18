<script lang="ts">
	import type { Snippet } from 'svelte';
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { namespace, refreshTrigger } from '#lib/stores/index.js';
	import { DetailPanel } from '#lib/components/layout/index.js';
	import { StatusBadge, PageTitle } from '#lib/components/common/index.js';
	import { DetailLoader } from '#lib/client/detailLoader.svelte.js';
	import { badgeReason, KIND_VIEWS, type KindPlural } from '#lib/kind-views.js';
	import type { DeclaredObject } from '#lib/types/kubemoot.js';
	import type { PageRoute } from '#lib/page-definitions.js';
	import KindDescription from './KindDescription.svelte';

	interface Props {
		plural: KindPlural;
		/** The detail page's route, which has the page's definition. */
		route: PageRoute;
		/** The kind as the header names it, such as "Bus access". */
		kind: string;
		/** A kind that belongs to the cluster is read without a namespace. */
		clusterScoped?: boolean;
		/** A kind with its own body, such as an archetype, draws it here; the default is the kind's facts. */
		body?: Snippet<[DeclaredObject]>;
		/** Called whenever the page reloads, for what the body reads besides the object itself. */
		onReload?: () => void;
	}

	let { plural, route, kind, clusterScoped = false, body, onReload }: Props = $props();

	const view = $derived(KIND_VIEWS[plural]);
	// svelte-ignore state_referenced_locally
	const detail = new DetailLoader<DeclaredObject>(kind.toLowerCase());

	const name = $derived(page.params.name as string);
	const ns = $derived(page.url.searchParams.get('namespace') || $namespace);

	$effect(() => detail.follow(plural, name, clusterScoped ? '' : ns));
	$effect(() => {
		ns;
		$refreshTrigger;
		const url = resolve(`/api/kubemoot/${plural}/[name]` as '/api/kubemoot/skills/[name]', { name });
		void detail.refresh(clusterScoped ? url : `${url}?namespace=${ns}`);
		onReload?.();
	});

	const badge = $derived(detail.resource ? view.state(detail.resource) : null);
	const reason = $derived(detail.resource ? badgeReason(view, detail.resource) : null);
</script>

<DetailPanel {route} title={name} loading={detail.loading} error={detail.error} errorContext={detail.errorContext} resource={detail.resource}>
	{#snippet header()}
		<div class="header-content">
			<div class="title-section">
				<span class="kind">{kind}</span>
				<PageTitle {route} title={name} />
			</div>
			{#if badge}
				<StatusBadge status={badge.status} label={badge.label} />
			{/if}
		</div>
		{#if reason}<p class="reason">{reason}</p>{/if}
	{/snippet}

	{#snippet children()}
		{#if detail.resource}
			{#if body}
				{@render body(detail.resource)}
			{:else}
				<KindDescription resource={detail.resource} {view} />
			{/if}
		{/if}
	{/snippet}
</DetailPanel>

<style>
	.header-content { display: flex; align-items: flex-start; justify-content: space-between; gap: 1rem; }
	.title-section { display: flex; flex-direction: column; gap: 0.25rem; }
	.reason { margin: 0.5rem 0 0; font-size: 0.85rem; color: var(--color-text-muted); }
	.kind { font-size: 0.75rem; font-weight: 500; text-transform: uppercase; letter-spacing: 0.05em; color: var(--color-text-muted); }
</style>
