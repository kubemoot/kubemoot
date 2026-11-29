<script lang="ts">
	import { errorOnFailure, loadingOnStart } from '#lib/client/refresh-state.js';
	import { modelServerStatus } from '#lib/resource-status.js';
	import { healthNote, healthRows } from '#lib/engine-health.js';
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { namespace, refreshTrigger } from '#lib/stores/index.js';
	import { DetailPanel } from '#lib/components/layout/index.js';
	import { Section, InfoRow, StatusBadge, PageTitle } from '#lib/components/common/index.js';
	import type { ModelServer } from '#lib/types/kubemoot.js';
	import { calibrationBadge, calibrationRows, hasCalibration } from '#lib/server-calibration.js';
	import { formatBytes, formatMiB } from '#lib/format.js';
	import { acceleratorMemoryTotalMiB, acceleratorMemoryUsedMiB, loadedAcceleratorMemory } from '#lib/accelerator-capacity.js';
	import UsageBar from '#lib/components/common/UsageBar.svelte';
	import { fetchAcceleratorView, type AcceleratorView } from '#lib/client/accelerator-data.js';
	import { serverAccelerator } from '#lib/accelerator-status.js';
	import { measuredUse } from '#lib/accelerator-use.js';
	import { formatTimestamp } from '#lib/discussion-timing.js';

	let server = $state<ModelServer | null>(null);
	let loaded = false;
	let loading = $state(true);
	let error = $state<string | null>(null);

	const name = $derived(page.params.name as string);
	const ns = $derived(page.url.searchParams.get('namespace') || $namespace);

	async function fetchServer() {
		loading = loadingOnStart(loaded);
		error = null;

		try {
			const res = await fetch(`${resolve('/api/kubemoot/modelservers/[name]', { name })}?namespace=${ns}`);
			if (!res.ok) throw new Error('Server not found');
			server = await res.json();
		} catch (e) {
			error = errorOnFailure(loaded, e, 'Failed to fetch server');
		} finally {
			loaded = loaded || error === null;
			loading = false;
		}
	}

	onMount(() => {
		fetchServer();
	});

	$effect(() => {
		ns;
		$refreshTrigger;
		fetchServer();
	});

	// Which accelerator the server runs on and how it is working; read apart so its absence only removes this section.
	let view = $state<AcceleratorView | null>(null);
	$effect(() => {
		$refreshTrigger;
		void fetchAcceleratorView({ nodes: resolve('/api/nodes'), usage: resolve('/api/node-usage'), accelerators: resolve('/api/accelerator-use') }).then((v) => (view = v));
	});
	const accelerator = $derived(server && view ? serverAccelerator(server, view.nodes, view.holdersByNode, measuredUse(view.use)) : undefined);
	const acceleratorBars = $derived([accelerator?.busy, accelerator?.memory].filter((b) => b !== undefined));

	const status = $derived(modelServerStatus(server?.status));

	// "3 min ago" keeps up with the clock, not only with a refresh of the server.
	let nowMs = $state(Date.now());
	$effect(() => {
		const tick = setInterval(() => (nowMs = Date.now()), 30_000);
		return () => clearInterval(tick);
	});
	const healthFigures = $derived(healthRows(server?.status?.health, nowMs));
	const healthLine = $derived(healthNote(server?.status?.health, nowMs));

	const capacity = $derived(server?.status?.capacity);
	const calibration = $derived(server?.status?.calibration);
	const calibrationTable = $derived(calibrationRows(calibration));
	const loadedModels = $derived(capacity?.loadedModels ?? []);
	const loadedNames = $derived(new Set(loadedModels.map((m) => m.name)));
	const cachedOnly = $derived(
		(capacity?.availableModels ?? [])
			.map((m) => (typeof m === 'string' ? m : m.name))
			.filter((n) => !loadedNames.has(n))
	);


	function modelDetailsHref(modelName: string): string {
		if (!server) return '#';
		const pns = encodeURIComponent(server.metadata.namespace ?? 'kubemoot');
		return `${resolve('/models')}?model=${encodeURIComponent(modelName)}&server=${encodeURIComponent(server.metadata.name)}&namespace=${pns}`;
	}
</script>

<DetailPanel route="/modelservers/[name]" title={name} subtitle="Model Server" {loading} {error} resource={server}>
	{#snippet header()}
		<div class="header-content">
			<div class="title-section">
				<span class="kind">Model Server</span>
				<PageTitle route="/modelservers/[name]" title={name} />
			</div>
			{#if server}
				<StatusBadge {status} label={server.status?.phase || 'Unknown'} />
			{/if}
		</div>
	{/snippet}

	{#snippet children()}
		{#if server}
			<div class="sections">
				<Section title="Spec">
					<InfoRow label="Type" value={server.spec.type} />
					<InfoRow label="Endpoint" value={server.spec.endpoint} mono />
					<InfoRow label="Secret Ref" value={server.spec.secretRef} mono />
				</Section>

				<Section title="Status">
					<InfoRow label="Ready" value={server.status?.ready ? 'Yes' : 'No'} />
					<InfoRow label="Phase" value={server.status?.phase} />
					<InfoRow label="Message" value={server.status?.message} />
				</Section>

				{#if healthFigures.length > 0 || healthLine}
					<Section title="Engine health">
						{#each healthFigures as row (row.label)}
							<InfoRow label={row.label} value={row.value} />
						{/each}
						{#if healthLine}
							<InfoRow label="Health" value={healthLine} />
						{/if}
					</Section>
				{/if}

				{#if server.status?.serverInfo}
					<Section title="Server Info">
						<InfoRow label="Version" value={server.status.serverInfo.version} />
						<InfoRow label="Last Checked" value={server.status.serverInfo.lastChecked} />
						{#if server.status.serverInfo.rateLimits}
							<InfoRow label="Requests/min" value={server.status.serverInfo.rateLimits.requestsPerMinute} />
							<InfoRow label="Tokens/min" value={server.status.serverInfo.rateLimits.tokensPerMinute} />
						{/if}
					</Section>
				{/if}

				{#if accelerator}
					<Section title="Accelerator">
						<InfoRow label="Type" value={accelerator.label} />
						<InfoRow label="Node" value={accelerator.node} mono />
						{#if accelerator.unavailable}
							<InfoRow label="Available to Kubemoot" value={accelerator.unavailable} />
						{:else}
							<div class="usage-bars">
								{#each acceleratorBars as b (b.label)}
									<UsageBar label={b.label} text={b.text} fraction={b.fraction} level={b.level} />
								{/each}
							</div>
						{/if}
					</Section>
				{/if}

				{#if capacity}
					<Section title="Capacity">
						{#if capacity.nodeName}
							<InfoRow label="Node" value={capacity.nodeName} mono />
						{/if}
						{#if capacity.maxParallel !== undefined}
							<InfoRow label="Max Parallel" value={capacity.maxParallel} />
						{/if}
						{#if acceleratorMemoryTotalMiB(capacity) !== undefined}
							<InfoRow label="Accelerator memory used" value="{formatMiB(acceleratorMemoryUsedMiB(capacity))} / {formatMiB(acceleratorMemoryTotalMiB(capacity))}" />
						{:else if acceleratorMemoryUsedMiB(capacity) !== undefined}
							<InfoRow label="Accelerator memory used" value={formatMiB(acceleratorMemoryUsedMiB(capacity))} />
						{/if}
						{#if capacity.lastProbed}
							<InfoRow label="Last Probed" value={capacity.lastProbed} />
						{/if}
					</Section>
				{/if}

				<Section title="Calibration">
					{#if hasCalibration(calibration)}
						<div class="calibration-head">
							<StatusBadge status={calibrationBadge(calibration.phase)} label={calibration.phase || 'Unknown'} />
							{#if calibration.message}<span class="model-meta">{calibration.message}</span>{/if}
						</div>
						<InfoRow label="Engine" value={calibration.engineVersion} />
						<InfoRow label="Completed" value={formatTimestamp(calibration.completedAt)} />
						{#if calibrationTable.length > 0}
							<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
							<div class="calibration-table" role="region" aria-label="Calibration per model" tabindex="0">
								<table>
									<caption class="sr-only">What calibration measured for each model on {name}</caption>
									<thead>
										<tr>
											<th scope="col">Model</th><th scope="col">Fits</th><th scope="col">Load</th>
											<th scope="col">Generate</th><th scope="col">Prompt</th>
											<th scope="col">Parallel</th><th scope="col">Memory</th>
										</tr>
									</thead>
									<tbody>
										{#each calibrationTable as row (row.model)}
											<tr>
												<td class="mono">
													{row.model}
													{#if row.outcome === 'measured' && row.fits && row.reason}<div class="model-meta">{row.reason}</div>{/if}
												</td>
												<td>{row.fits ? 'yes' : 'no'}</td>
												{#if row.outcome !== 'measured'}
													<td colspan="5" class="model-meta">
														<strong>{row.outcome}</strong>{row.reason ? `: ${row.reason}` : ''}
													</td>
												{:else}
													<td>{row.load}</td>
													{#if row.fits}
														<td>{row.generate}</td><td>{row.prompt}</td>
														<td>{row.parallel}</td><td>{row.resident}</td>
													{:else}
														<td colspan="4" class="model-meta">{row.reason}</td>
													{/if}
												{/if}
											</tr>
										{/each}
									</tbody>
								</table>
							</div>
						{/if}
					{:else}
						<span class="model-meta">Not calibrated yet.</span>
					{/if}
				</Section>

				{#if loadedModels.length > 0}
					<Section title="Loaded in accelerator memory ({loadedModels.length})">
						<div class="model-list">
							{#each loadedModels as m (m.name)}
								<div class="model-row">
									<span class="model-state loaded" title="In accelerator memory"></span>
									<a class="model-name mono" href={modelDetailsHref(m.name)}>{m.name}</a>
									<span class="model-meta">{formatBytes(loadedAcceleratorMemory(m))}</span>
									{#if m.expiresAt}
										<span class="model-meta">expires {new Date(m.expiresAt).toLocaleTimeString()}</span>
									{/if}
								</div>
							{/each}
						</div>
					</Section>
				{/if}

				{#if cachedOnly.length > 0}
					<Section title="Cached on disk ({cachedOnly.length})" collapsible defaultOpen={true}>
						<div class="model-list">
							{#each cachedOnly as n (n)}
								<div class="model-row">
									<span class="model-state cached" title="On disk"></span>
									<a class="model-name mono" href={modelDetailsHref(n)}>{n}</a>
								</div>
							{/each}
						</div>
					</Section>
				{/if}

				<Section title="Metadata" collapsible defaultOpen={false}>
					<InfoRow label="Namespace" value={server.metadata.namespace} />
					<InfoRow label="UID" value={server.metadata.uid} mono />
					<InfoRow label="Created" value={server.metadata.creationTimestamp} />
					<InfoRow label="Resource Version" value={server.metadata.resourceVersion} mono />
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
		align-items: flex-start;
		justify-content: space-between;
		gap: 1rem;
	}

	.title-section {
		display: flex;
		flex-direction: column;
		gap: 0.25rem;
	}

	.kind {
		font-size: 0.75rem;
		font-weight: 500;
		text-transform: uppercase;
		letter-spacing: 0.05em;
		color: var(--color-text-muted);
	}

	.sections {
		display: flex;
		flex-direction: column;
		gap: 1.5rem;
	}

	.model-list {
		display: flex;
		flex-direction: column;
		gap: 0.4rem;
	}

	.model-row {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		font-size: 0.85rem;
	}

	.model-state {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		flex-shrink: 0;
	}

	.model-state.loaded {
		background-color: var(--color-success, #10b981);
		box-shadow: 0 0 4px var(--color-success, #10b981);
	}

	.model-state.cached {
		background-color: var(--color-text-muted, #6b7280);
		opacity: 0.6;
	}

	.model-name {
		font-family: var(--font-mono);
		color: var(--color-primary, #60a5fa);
		text-decoration: none;
	}

	.model-name:hover {
		text-decoration: underline;
	}

	.model-meta {
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.calibration-head {
		display: flex;
		align-items: center;
		gap: 0.75rem;
		margin-bottom: 0.5rem;
	}

	.calibration-table {
		overflow-x: auto;
		margin-top: 0.5rem;
	}

	.calibration-table table {
		border-collapse: collapse;
		font-size: 0.8rem;
		font-variant-numeric: tabular-nums;
	}

	.calibration-table th,
	.calibration-table td {
		padding: 0.3rem 0.75rem 0.3rem 0;
		text-align: left;
		white-space: nowrap;
	}

	.calibration-table th {
		color: var(--color-text-muted);
		font-weight: 500;
	}

	.mono {
		font-family: var(--font-mono);
	}

	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		padding: 0;
		margin: -1px;
		overflow: hidden;
		clip: rect(0, 0, 0, 0);
		white-space: nowrap;
		border: 0;
	}
</style>
