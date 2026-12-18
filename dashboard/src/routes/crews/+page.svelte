<script lang="ts">
	import { narrowToCrew } from '#lib/crew-narrowing.js';
	import ErrorReport from '#lib/components/common/ErrorReport.svelte';
	import { chartVersion } from '#lib/crew-chart.js';
	import { crewDisplayName, crewTechnicalHint } from '#lib/crew-display-name.js';
	import { WAITING_FOR_CAPACITY, capacityCondition, crewCanAnswer, crewPhaseLabel } from '#lib/crew-phase.js';
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { crew as crewChoice, namespace } from '#lib/stores/index.js';
	import { PageTitle } from '#lib/components/common/index.js';
	import CrewActions from '#lib/components/crews/CrewActions.svelte';
	import { page } from '$app/state';
	import type { Crew } from '#lib/types/kubemoot.js';
	import { LiveList } from '#lib/client/liveList.svelte.js';

	const live = new LiveList<Crew>('crews');
	onMount(() => {
		live.start($namespace);
		return () => live.stop();
	});
	$effect(() => {
		live.setNamespace($namespace);
	});

	const signedIn = $derived(!!page.data.user);
	// A crew the person has just deleted says so until the operator has finished cleaning up and the watch drops it.
	let deleting = $state<Set<string>>(new Set());
	const keyOf = (c: Crew) => `${c.metadata.namespace}/${c.metadata.name}`;
	const isDeleting = (c: Crew) => deleting.has(keyOf(c)) || !!c.metadata.deletionTimestamp;
	const crews = $derived(narrowToCrew('crews', live.items, $crewChoice).map((n) => n.item));
</script>

<div class="page-header">
	<PageTitle route="/crews" />
	<span class="count">{crews.length}</span>
</div>

{#if live.loading}
	<p class="status-msg">Loading crews...</p>
{:else if live.error}
	<p class="status-msg error"><ErrorReport message={live.error} status={live.errorContext?.status} method={live.errorContext?.method} path={live.errorContext?.path} /></p>
{:else if crews.length === 0}
	<p class="status-msg">No crews found in namespace <code>{$namespace}</code></p>
{:else}
	<div class="crew-grid">
		{#each crews as crew (keyOf(crew))}
			{@const status = crew.status}
			{@const ready = crewCanAnswer(status?.phase, status?.ready)}
			{@const phase = isDeleting(crew) ? 'Deleting' : (status?.phase ?? 'Unknown')}
			{@const discussing = !!status?.discussionEndpoint}
			{@const version = chartVersion(crew.metadata.labels)}
			{@const technical = crewTechnicalHint(crew)}
			<div class="crew-item">
			<div class="crew-card card-stretch" class:ready class:discussing>
				<div class="card-top">
					<div class="crew-names">
						<div class="crew-name" title={technical}><a class="stretched-link" href="{resolve('/crews/[name]', { name: crew.metadata.name })}?namespace={crew.metadata.namespace}">{crewDisplayName(crew)}</a></div>
						{#if technical}
							<div class="crew-technical-name">{technical}</div>
						{/if}
					</div>
					<div class="badges">
						{#if version}
							<span class="chart-badge" title="Helm chart version">v{version}</span>
						{/if}
						<span class="phase-badge" class:phase-ready={phase === 'Ready'} class:phase-error={phase === 'Error'} class:phase-deploying={phase === 'Deploying'} class:phase-pending={phase === 'Pending'} class:phase-waiting={phase === WAITING_FOR_CAPACITY} title={capacityCondition(status?.conditions)?.message}>
							{crewPhaseLabel(phase)}
						</span>
					</div>
				</div>

				{#if crew.spec.description}
					<p class="crew-desc">{crew.spec.description}</p>
				{/if}

				<div class="crew-stats">
					{#if status?.agentCount != null}
						<div class="stat">
							<span class="stat-value">{status.agentCount}</span>
							<span class="stat-label">Agents</span>
						</div>
					{/if}
					{#if status?.coordinatorRef}
						<div class="stat">
							<span class="stat-value coord">{status.coordinatorRef}</span>
							<span class="stat-label">Coordinator</span>
						</div>
					{/if}
				</div>

				<div class="crew-footer">
					<span class="ns-label">{crew.metadata.namespace}</span>
					{#if discussing}
						<span class="discuss-badge" title="Discussion infrastructure is provisioned (coordinator endpoint reachable). Does not indicate whether a thread is currently in flight.">Discussion Enabled</span>
					{:else}
						<span class="discuss-off">Discussion Disabled</span>
					{/if}
				</div>
			</div>
			<div class="crew-menu">
				<CrewActions {crew} {signedIn} canDelete={!isDeleting(crew)} openHref="{resolve('/crews/[name]', { name: crew.metadata.name })}?namespace={crew.metadata.namespace}" ondeleted={(c) => (deleting = new Set([...deleting, keyOf(c)]))} />
			</div>
			</div>
		{/each}
	</div>
{/if}

<style>
	.page-header {
		display: flex; align-items: center; gap: 0.75rem; margin-bottom: 1.5rem;
	}
	.count {
		background: var(--color-bg-tertiary); padding: 0.15rem 0.6rem;
		border-radius: 999px; font-size: 0.8rem; color: var(--color-text-muted);
	}

	.status-msg { color: var(--color-text-muted); padding: 2rem; text-align: center; }
	.status-msg.error { color: var(--color-error); }
	.status-msg code { color: var(--color-cyan); font-family: var(--font-mono); }

	.crew-grid {
		display: grid; grid-template-columns: repeat(auto-fill, minmax(340px, 1fr));
		gap: 1rem;
	}

	.crew-item { position: relative; display: flex; flex-direction: column; gap: 0.4rem; }
	.crew-menu { position: absolute; right: 0.75rem; bottom: 0.7rem; display: flex; }
	.crew-item .crew-card { flex: 1; }
	.crew-card {
		background: var(--color-bg-secondary);
		border: 1px solid var(--color-border);
		border-radius: 0.5rem; padding: 1.25rem;
		text-decoration: none; color: var(--color-text);
		display: flex; flex-direction: column; gap: 0.75rem;
		transition: all 0.15s;
	}
	.crew-card:hover {
		border-color: var(--color-primary);
		text-decoration: none;
		transform: translateY(-1px);
	}
	.crew-card.discussing {
		border-left: 3px solid var(--color-success);
	}

	.card-top { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 0.25rem 0.5rem; }
	.crew-names { min-width: 0; }
	.crew-name { font-family: var(--font-mono); font-size: 1.1rem; font-weight: 600; color: var(--color-primary); overflow-wrap: break-word; }
	.crew-technical-name { font-family: var(--font-mono); font-size: 0.75rem; color: var(--color-text-muted); }
	.badges { display: flex; align-items: center; gap: 0.4rem; flex-shrink: 0; }

	.chart-badge {
		white-space: nowrap;
		font-size: 0.7rem; font-weight: 500; padding: 0.15rem 0.5rem;
		border-radius: 999px; font-family: var(--font-mono);
		background: var(--color-bg-tertiary); color: var(--color-text-muted);
		border: 1px solid var(--color-border);
	}

	.phase-badge {
		font-size: 0.7rem; font-weight: 600; padding: 0.15rem 0.5rem;
		border-radius: 999px; text-transform: uppercase; letter-spacing: 0.04em;
	}
	.phase-ready { background: rgba(34, 197, 94, 0.15); color: var(--color-success); }
	.phase-error { background: rgba(239, 68, 68, 0.15); color: var(--color-error); }
	.phase-deploying { background: rgba(59, 130, 246, 0.15); color: var(--color-primary); }
	.phase-pending { background: var(--color-bg-tertiary); color: var(--color-text-muted); }
	.phase-waiting { background: rgba(234, 179, 8, 0.15); color: var(--color-warning, #eab308); }

	.crew-desc { font-size: 0.85rem; color: var(--color-text-muted); line-height: 1.4; }

	.crew-stats { display: flex; gap: 1.5rem; }
	.stat { display: flex; flex-direction: column; gap: 0.1rem; }
	.stat-value { font-size: 1.1rem; font-weight: 600; }
	.stat-value.coord { font-family: var(--font-mono); font-size: 0.8rem; color: var(--color-cyan); }
	.stat-label { font-size: 0.65rem; color: var(--color-text-muted); text-transform: uppercase; letter-spacing: 0.05em; }

	.crew-footer {
		display: flex; justify-content: space-between; align-items: center;
		padding-top: 0.5rem; border-top: 1px solid var(--color-border);
		font-size: 0.75rem; padding-right: 2.25rem; min-height: 1.75rem;
	}
	.ns-label { color: var(--color-text-muted); font-family: var(--font-mono); }
	.discuss-badge { color: var(--color-success); font-weight: 500; }
	.discuss-off { color: var(--color-text-muted); }
</style>
