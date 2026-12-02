<script lang="ts">
	// Kubemoot Dashboard - Overview Page
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { namespace, refreshTrigger, threads, historyLoaded, initDiscussions } from '#lib/stores/index.js';
	import { PageTitle } from '#lib/components/common/index.js';
	import OverviewTile from '#lib/components/overview/OverviewTile.svelte';
	import NeedsAttention from '#lib/components/overview/NeedsAttention.svelte';
	import { overviewNamespace } from '#lib/overview-counts.js';
	import { buildOverview, hiddenTilesLine, withoutRefused, type OverviewData } from '#lib/overview-model.js';
	import { operatorDetailRefused } from '#lib/operator-detail.js';
	import { fetchAcceleratorUse } from '#lib/client/accelerator-data.js';
	import type { NatsStatus } from '#lib/nats/status.js';

	// Each source is read on its own: undefined while it loads, null when it could not be read, so one
	// failing read shows "Unavailable" on its own tile and never a zero, and never blocks the rest.
	let data = $state<OverviewData>({
		componentStatuses: undefined,
		operator: undefined,
		nodes: undefined,
		metrics: undefined,
		pods: undefined,
		acceleratorUse: undefined,
		crews: undefined,
		modelServers: undefined,
		models: undefined,
		embeddingModels: undefined,
		mcpServers: undefined,
		mcpGateways: undefined,
		ragSources: undefined,
		agents: undefined,
		suites: undefined,
		nats: undefined,
		threads: undefined
	});

	// The sources this account was refused (401 or 403): their tiles are not shown, and one line says so.
	let refused = $state<Set<keyof OverviewData>>(new Set());
	let refusedNow = new Set<keyof OverviewData>();

	async function read<T>(url: string, pick: (body: never) => T, source: keyof OverviewData): Promise<T | null> {
		try {
			const r = await fetch(url);
			if (r.status === 401 || r.status === 403) refusedNow.add(source);
			if (!r.ok) throw new Error(`HTTP ${r.status}`);
			return pick((await r.json()) as never);
		} catch {
			return null;
		}
	}

	const items = (body: { items?: never[] }) => body.items ?? [];

	function listUrl(plural: string, ns: string): string {
		return `${resolve('/api/kubemoot/crews').replace(/crews$/, plural)}?namespace=${ns}`;
	}

	async function readNats(): Promise<NatsStatus | null> {
		return read(resolve('/api/nats/status'), (body: NatsStatus) => body, 'nats');
	}

	async function refresh(ns: string) {
		refusedNow = new Set();
		const own = (plural: string) => listUrl(plural, overviewNamespace(plural, ns));
		const [componentStatuses, operator, nodes, usage, acceleratorUse, crews, modelServers, models, embeddingModels, mcpServers, mcpGateways, ragSources, agents, suites, nats] =
			await Promise.all([
				read(resolve('/api/kubemoot/componentstatuses'), (b: never) => b, 'componentStatuses'),
				read(resolve('/api/kubemoot/operator'), (b: never) => b, 'operator'),
				read(resolve('/api/nodes'), (b: { nodes?: never[] }) => b.nodes ?? [], 'nodes'),
				read(resolve('/api/node-usage'), (b: { metrics: never; pods: never }) => b, 'metrics'),
				fetchAcceleratorUse(resolve('/api/accelerator-use')),
				read(own('crews'), items, 'crews'),
				read(own('modelservers'), items, 'modelServers'),
				read(own('models'), items, 'models'),
				read(own('embeddingmodels'), items, 'embeddingModels'),
				read(own('mcpservers'), items, 'mcpServers'),
				read(own('mcpgateways'), items, 'mcpGateways'),
				read(own('ragsources'), items, 'ragSources'),
				read(own('agents'), items, 'agents'),
				read(listUrl('crewfitnesssuites', ns), items, 'suites'),
				readNats()
			]);
		if (operatorDetailRefused(operator)) refusedNow.add('operator');
		refused = refusedNow;
		data = {
			threads: undefined,
			componentStatuses,
			operator,
			nodes,
			metrics: usage?.metrics,
			pods: usage?.pods,
			acceleratorUse,
			crews,
			modelServers,
			models,
			embeddingModels,
			mcpServers,
			mcpGateways,
			ragSources,
			agents,
			suites,
			nats
		};
	}

	onMount(() => {
		initDiscussions();
	});

	$effect(() => {
		$refreshTrigger;
		void refresh($namespace);
	});

	const overview = $derived(
		buildOverview({ ...data, threads: $historyLoaded ? [...$threads.values()] : undefined }, Date.now())
	);
	const shown = $derived(withoutRefused(overview.tiles, refused));
</script>

<div class="overview">
	<header class="header">
		<PageTitle route="/" notes={$namespace === '' ? [] : [`Showing the Moot of namespace ${$namespace}. Nodes, model servers, models and embedding models are shared by every crew and always counted in full.`]} />
	</header>

	<NeedsAttention findings={overview.attention} />

	<div class="grid">
		{#each shown.tiles as tile (tile.key)}
			<OverviewTile {tile} />
		{/each}
	</div>
	{#if shown.hidden.length > 0}
		<p class="hidden-tiles">{hiddenTilesLine(shown.hidden)}</p>
	{/if}
</div>

<style>
	.overview {
		max-width: 1200px;
	}

	.header {
		margin-bottom: 1.5rem;
	}

	.hidden-tiles {
		margin-top: 1rem;
		font-size: 0.85rem;
		color: var(--color-text-muted);
	}

	.grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
		gap: 1rem;
	}
</style>
