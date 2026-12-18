<script lang="ts">
	import ErrorReport from '#lib/components/common/ErrorReport.svelte';
	// The Moot of each namespace the signed-in person may read: its door address, its crews and
	// its conditions. Each Moot is read with the person's own token by the dashboard server, so a
	// Moot they may not read says so instead of going missing.
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { PageTitle } from '#lib/components/common/index.js';
	import { selectedScope } from '#lib/stores/index.js';
	import type { MootRow } from '#lib/moot-directory.js';

	let rows = $state<MootRow[]>([]);
	let loading = $state(true);
	let error = $state('');

	async function load() {
		try {
			const res = await fetch(resolve('/api/moots'));
			const body = (await res.json()) as { moots?: MootRow[]; error?: string };
			if (!res.ok) throw new Error(body.error || `The dashboard answered ${res.status}.`);
			rows = body.moots ?? [];
			error = '';
		} catch (e) {
			error = e instanceof Error ? e.message : 'The Moots could not be read.';
		} finally {
			loading = false;
		}
	}

	onMount(() => void load());

	const ABSENT: Record<string, string> = {
		denied: 'Your account may not list Moots. Ask the cluster administrator to let you list them in the reports API.',
		error: 'No Moot owns this namespace yet, or the Moots could not be listed just now.'
	};
</script>

<div class="page-header">
	<PageTitle route="/moot" />
	<span class="count">{rows.length}</span>
</div>

{#if loading}
	<p class="status-msg">Loading Moots...</p>
{:else if error}
	<p class="status-msg error" role="alert"><ErrorReport message={error} /></p>
{:else if rows.length === 0}
	<p class="status-msg">No namespace with crews that your account may read.</p>
{:else}
	<div class="moot-grid">
		{#each rows as row (row.namespace)}
			<section class="moot-card" class:card-stretch={row.state === 'found'} class:chosen={$selectedScope?.namespace === row.namespace} aria-label="Moot {row.name}">
				<h2 class="ns token">
					{#if row.state === 'found'}<a class="stretched-link" href="{resolve('/moot/[name]', { name: row.name })}">{row.name}</a>{:else}{row.name}{/if}
				</h2>
				{#if row.name !== row.namespace}<p class="namespace">Namespace <span class="mono">{row.namespace}</span></p>{/if}
				{#if row.state === 'found'}
					<dl>
						<dt>Door</dt>
						<dd class="mono">{row.doorAddress || 'Not published yet'}</dd>
					</dl>
					<ul class="conditions">
						{#each row.conditions as c (c.type)}
							<li class="condition status-{c.status.toLowerCase()}">
								<span class="type">{c.type}</span>
								<span class="status">{c.status}</span>
								{#if c.type === 'Bus' && c.message}<span class="message">{c.message}</span>{/if}
							</li>
						{/each}
					</ul>
				{:else}
					<p class="absent">{ABSENT[row.state]}</p>
				{/if}
				<div class="crews">
					<span class="label">Crews</span>
					{#if row.crews.length === 0}
						<span class="muted">None</span>
					{:else}
						{#each row.crews as name (name)}
							<a class="crew card-inner" href="{resolve('/crews/[name]', { name })}?namespace={encodeURIComponent(row.namespace)}">{name}</a>
						{/each}
					{/if}
				</div>
			</section>
		{/each}
	</div>
{/if}

<style>
	.page-header { display: flex; align-items: center; gap: 0.75rem; margin-bottom: 1rem; }
	.count { font-size: 0.8rem; color: var(--color-text-muted); }
	.status-msg { color: var(--color-text-muted); }
	.status-msg.error { color: var(--color-error); }
	.moot-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(320px, 1fr)); gap: 1rem; }
	.moot-card {
		display: flex; flex-direction: column; gap: 0.6rem; padding: 1rem 1.25rem;
		background: var(--color-bg-secondary); border: 1px solid var(--color-border); border-radius: 0.5rem; min-width: 0;
	}
	.moot-card.chosen { border-color: var(--color-primary); }
	.namespace { margin: 0; font-size: 0.8rem; color: var(--color-text-muted); }
	.ns a { color: var(--color-primary); text-decoration: underline; text-underline-offset: 0.2em; }
	.ns a:hover { text-decoration-thickness: 2px; }
	.ns { margin: 0; font-family: var(--font-mono); font-size: 1.05rem; color: var(--color-primary); }
	dl { margin: 0; display: grid; grid-template-columns: auto 1fr; gap: 0.2rem 0.75rem; font-size: 0.85rem; }
	dt { color: var(--color-text-muted); }
	dd { margin: 0; min-width: 0; overflow-wrap: break-word; }
	.mono { font-family: var(--font-mono); font-size: 0.8rem; }
	.conditions { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 0.3rem; font-size: 0.85rem; }
	.condition { display: flex; flex-wrap: wrap; gap: 0.2rem 0.6rem; align-items: baseline; }
	.type { font-weight: 600; min-width: 7rem; }
	.status { font-size: 0.7rem; font-weight: 600; padding: 0.1rem 0.5rem; border-radius: 999px; background: var(--color-bg-tertiary); color: var(--color-text-muted); }
	.status-true .status { background: rgba(34, 197, 94, 0.15); color: var(--color-success); }
	.status-false .status { background: rgba(239, 68, 68, 0.15); color: var(--color-error); }
	.message { color: var(--color-text-muted); font-size: 0.8rem; overflow-wrap: break-word; }
	.absent { margin: 0; color: var(--color-text-muted); font-size: 0.85rem; }
	.crews { display: flex; flex-wrap: wrap; gap: 0.3rem 0.5rem; align-items: baseline; font-size: 0.85rem; }
	.label { color: var(--color-text-muted); font-size: 0.7rem; text-transform: uppercase; letter-spacing: 0.05em; }
	.crew { font-family: var(--font-mono); font-size: 0.8rem; }
	.muted { color: var(--color-text-muted); }
</style>
