<script lang="ts">
	import { errorOnFailure, loadingOnStart } from '#lib/client/refresh-state.js';
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { refreshTrigger } from '#lib/stores/index.js';
	import { DetailPanel } from '#lib/components/layout/index.js';
	import { Section, InfoRow, PageTitle } from '#lib/components/common/index.js';
	import HealthBadge from '#lib/components/common/HealthBadge.svelte';
	import { formatTimestamp } from '#lib/discussion-timing.js';
	import { capacityRows, conditionRows, podPhaseOk, staticFacts, taintText } from '#lib/node-detail.js';
	import { isNodeReady, nodeHealth, nodeProblems } from '#lib/node-usage.js';
	import { acceleratorStatus, PODS_OFFLINE_TEXT } from '#lib/accelerator-status.js';
	import { measuredUse, useProblem, type AcceleratorUseResponse } from '#lib/accelerator-use.js';
	import { fetchAcceleratorUse, fetchModelServers } from '#lib/client/accelerator-data.js';
	import type { ModelServer } from '#lib/types/kubemoot.js';
	import { nodeAccelerator } from '#lib/node-accelerator.js';
	import UsageBar from '#lib/components/common/UsageBar.svelte';
	import type { NodeWithAccelerator } from '#lib/types/k8s.js';
	import type { NodeMetric } from '#lib/node-usage.js';
	import type { NodePod, Reading } from '#lib/reading.js';

	let node = $state<NodeWithAccelerator | null>(null);
	let metrics = $state<Reading<Record<string, NodeMetric>> | null>(null);
	let pods = $state<Reading<NodePod[]> | null>(null);
	let servers = $state<ModelServer[] | undefined>(undefined);
	let acceleratorUse = $state<AcceleratorUseResponse | null>(null);
	let loaded = false;
	let loading = $state(true);
	let error = $state<string | null>(null);

	const name = $derived(page.params.name as string);

	async function fetchNode() {
		loading = loadingOnStart(loaded);
		error = null;
		try {
			const res = await fetch(resolve('/api/nodes/[name]', { name }));
			const body = await res.json();
			if (!res.ok) throw new Error(body.error ?? 'Node not found');
			if (node?.metadata.resourceVersion === undefined || node.metadata.resourceVersion !== body.node?.metadata?.resourceVersion) node = body.node;
			metrics = body.metrics;
			pods = body.pods;
		} catch (e) {
			error = errorOnFailure(loaded, e, 'Failed to fetch node');
		} finally {
			loaded = loaded || error === null;
			loading = false;
		}
		[servers, acceleratorUse] = await Promise.all([fetchModelServers(resolve('/api/kubemoot/modelservers')), fetchAcceleratorUse(resolve('/api/accelerator-use'))]);
	}

	onMount(() => {
		fetchNode();
	});

	$effect(() => {
		name;
		$refreshTrigger;
		fetchNode();
	});

	const metric = $derived(metrics?.available && node ? metrics.data[node.metadata.name] : undefined);
	const podList = $derived(pods?.available ? pods.data : undefined);
	const running = $derived(podList?.filter((p) => p.phase === 'Running').length);
	const health = $derived(node ? nodeHealth(node) : 'unknown');
	const problems = $derived(node ? nodeProblems(node) : []);
	const conditions = $derived(node ? conditionRows(node) : []);
	const capacity = $derived(node ? capacityRows(node, metric, running) : []);
	const ready = $derived(node ? isNodeReady(node) : true);
	const holders = $derived(podList?.filter((p) => p.accelerators > 0));
	const accelerator = $derived(node ? acceleratorStatus({ node, holders, servers, use: measuredUse(acceleratorUse) }) : undefined);
	const devices = $derived(node ? nodeAccelerator(node) : undefined);
	const noUse = $derived(useProblem(acceleratorUse));
	const accelerators = $derived([accelerator?.busy, accelerator?.memory].filter((b) => b !== undefined));
	const facts = $derived(node ? staticFacts(node) : []);
	const taints = $derived(node?.spec?.taints ?? []);
	const labels = $derived(Object.entries(node?.metadata.labels ?? {}).sort(([a], [b]) => a.localeCompare(b)));
</script>

<DetailPanel route="/nodes/[name]" title={name} {loading} {error} resource={node}>
	{#snippet header()}
		<div class="header-content">
			<div class="title-section">
				<span class="kind">Node</span>
				<PageTitle route="/nodes/[name]" title={name} />
			</div>
			{#if node}<HealthBadge health={health} size="md" />{/if}
		</div>
	{/snippet}

	{#snippet children()}
		{#if node}
			<div class="sections">
				{#if problems.length > 0}
					<ul class="problems" class:offline={problems.every((p) => p.health === 'idle')} data-testid="node-problems">
						{#each problems as p (p.text)}<li>{p.text}</li>{/each}
					</ul>
				{/if}

				<Section title="Conditions">
					<div class="table-wrap">
						<table data-testid="conditions">
							<thead>
								<tr><th scope="col">Condition</th><th scope="col">Status</th><th scope="col">Reason</th><th scope="col">Since</th><th scope="col">Message</th></tr>
							</thead>
							<tbody>
								{#each conditions as c (c.type)}
									<tr class:problem={c.problem}>
										<th scope="row">{c.type}</th>
										<td>{c.status}</td>
										<td>{c.reason ?? ''}</td>
										<td>{formatTimestamp(c.lastTransitionTime)}</td>
										<td class="message">{c.message ?? ''}</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
				</Section>

				<Section title="Capacity and use">
					{#if metrics && !metrics.available}
						<p class="muted" role="status">CPU and memory use are not shown: {metrics.reason}</p>
					{/if}
					{#if ready && pods && !pods.available}
						<p class="muted" role="status">Pods are not shown: {pods.reason}</p>
					{/if}
					<div class="table-wrap">
						<table data-testid="capacity">
							<thead>
								<tr><th scope="col">Resource</th><th scope="col">Capacity</th><th scope="col">Allocatable</th><th scope="col">In use</th></tr>
							</thead>
							<tbody>
								{#each capacity as r (r.resource)}
									<tr><th scope="row">{r.resource}</th><td>{r.capacity}</td><td>{r.allocatable}</td><td>{r.inUse}</td></tr>
								{/each}
							</tbody>
						</table>
					</div>
				</Section>

				{#if accelerator}
					<Section title="Accelerators">
						<InfoRow label="Type" value={accelerator.label} />
						<InfoRow label="Devices" value={devices?.count ?? 1} />
						{#if accelerator.unavailable}
							<InfoRow label="Available to Kubemoot" value={accelerator.unavailable} />
						{:else}
							{#if accelerator.serving?.kind === 'server'}
								<InfoRow label="Serving">
									<a href="{resolve('/modelservers/[name]', { name: accelerator.serving.name })}?namespace={accelerator.serving.namespace}" data-testid="serving">{accelerator.serving.name}</a>
									{accelerator.serving.models.length > 0 ? accelerator.serving.models.join(', ') : 'no model loaded'}
								</InfoRow>
							{:else if accelerator.serving?.kind === 'pod'}
								<InfoRow label="Serving" value="Held by {accelerator.serving.pod}" />
							{:else if accelerator.serving?.kind === 'free'}
								<InfoRow label="Serving" value="Free" />
							{/if}
							<div class="usage-bars">
								{#each accelerators as b (b.label)}
									<UsageBar label={b.label} text={b.text} fraction={b.fraction} level={b.level} />
								{/each}
							</div>
							{#if noUse}<p class="muted" role="status">Accelerator busy and memory are not shown: {noUse}</p>{/if}
						{/if}
					</Section>
				{/if}

				<Section title={podList && ready ? `Pods (${podList.length})` : 'Pods'}>
					{#if !ready}
						<p class="muted">Pods: {PODS_OFFLINE_TEXT}.</p>
					{:else if podList && podList.length === 0}
						<p class="muted">No pods run on this node.</p>
					{:else if podList}
						<div class="table-wrap pods">
							<table data-testid="pods">
								<thead>
									<tr><th scope="col">Pod</th><th scope="col">Namespace</th><th scope="col">Phase</th><th scope="col" class="num">Restarts</th></tr>
								</thead>
								<tbody>
									{#each podList as p (p.namespace + '/' + p.name)}
										<tr class:problem={!podPhaseOk(p.phase)}>
											<th scope="row" class="mono">{p.name}</th>
											<td>{p.namespace}</td>
											<td>{p.phase}</td>
											<td class="num" class:restarts={p.restarts > 0}>{p.restarts}</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</div>
					{/if}
				</Section>

				<Section title="Taints" collapsible defaultOpen={taints.length > 0}>
					{#if taints.length === 0}
						<p class="muted">None.</p>
					{:else}
						<ul class="chips">{#each taints as t (taintText(t))}<li class="mono">{taintText(t)}</li>{/each}</ul>
					{/if}
				</Section>

				<Section title="Labels" collapsible defaultOpen={false}>
					<ul class="chips">{#each labels as [k, v] (k)}<li class="mono">{k}{v ? `=${v}` : ''}</li>{/each}</ul>
				</Section>

				<Section title="Details">
					{#each facts as f (f.label)}
						<InfoRow label={f.label} value={f.value} mono />
					{/each}
				</Section>
			</div>
		{/if}
	{/snippet}
</DetailPanel>

<style>
	.usage-bars {
		display: flex;
		flex-direction: column;
		gap: 0.6rem;
		padding: 0.6rem 0 0.2rem;
	}

	.header-content {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 1rem;
	}
	.kind {
		font-size: 0.7rem;
		font-weight: 500;
		text-transform: uppercase;
		letter-spacing: 0.05em;
		color: var(--color-text-muted);
	}
	.sections {
		display: flex;
		flex-direction: column;
		gap: 1.25rem;
	}
	.problems {
		list-style: none;
		margin: 0;
		padding: 0.6rem 0.9rem;
		border-radius: 0.375rem;
		background: rgba(239, 68, 68, 0.1);
		border: 1px solid rgba(239, 68, 68, 0.3);
		font-size: 0.85rem;
	}
	.problems.offline {
		background: var(--color-bg-tertiary);
		border-color: var(--color-border);
		color: var(--color-text-muted);
	}
	.table-wrap {
		overflow-x: auto;
	}
	.table-wrap.pods {
		max-height: 22rem;
		overflow-y: auto;
	}
	table {
		width: 100%;
		border-collapse: collapse;
		font-size: 0.8rem;
	}
	th,
	td {
		text-align: left;
		padding: 0.4rem 0.6rem;
		border-bottom: 1px solid var(--color-border);
		vertical-align: top;
	}
	thead th {
		color: var(--color-text-muted);
		font-weight: 500;
		position: sticky;
		top: 0;
		background: var(--color-bg-secondary);
	}
	tbody th {
		font-weight: 500;
	}
	tr.problem td,
	tr.problem th {
		color: var(--color-error);
	}
	.message {
		color: var(--color-text-muted);
		overflow-wrap: anywhere;
	}
	.num {
		text-align: right;
	}
	.restarts {
		color: var(--color-warning);
		font-weight: 600;
	}
	.mono {
		font-family: var(--font-mono);
		font-size: 0.75rem;
	}
	.muted {
		color: var(--color-text-muted);
		font-size: 0.8rem;
		margin: 0 0 0.5rem;
	}
	.chips {
		display: flex;
		flex-wrap: wrap;
		gap: 0.4rem;
		list-style: none;
		margin: 0;
		padding: 0;
	}
	.chips li {
		background: var(--color-bg-tertiary);
		border-radius: 0.25rem;
		padding: 0.15rem 0.45rem;
		overflow-wrap: anywhere;
	}
</style>
