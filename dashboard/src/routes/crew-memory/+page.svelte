<script lang="ts">
	import ErrorReport from '#lib/components/common/ErrorReport.svelte';
	import { resolve } from '$app/paths';
	import { selectedScope } from '#lib/stores/index.js';
	import type { CrewScope } from '#lib/crewScope.js';
	import { InfoPopover, PageTitle } from '#lib/components/common/index.js';
	import { personExportUrl } from '#lib/crew-memory-export.js';
	import { formatTimestamp } from '#lib/discussion-timing.js';
	import MemoryExport from '#lib/components/memory/MemoryExport.svelte';
	import MemoryImport from '#lib/components/memory/MemoryImport.svelte';

	interface Fact {
		namespace: string;
		crew: string;
		topic: string;
		key: string;
		value: string;
		learnedBy: string;
		learnedAt: string;
		usedAt: string;
		scope?: 'moot' | 'crew' | 'person';
	}

	// Every fact is in exactly one scope. The crew is the one picked in the top bar, the same
	// selection the Discussions page uses.
	const SECTIONS = [
		{
			scope: 'moot',
			title: 'Moot',
			help: [
				'Moot memory',
				'Facts every crew of this Moot shares.',
				'A crew does not write them directly: they are the facts a crew had learned about the project when it retired, moved up to the Moot.'
			],
			empty: 'No crew has retired and left facts to the Moot yet.'
		},
		{
			scope: 'crew',
			title: 'Crew',
			help: ['Crew memory', "This crew's own working memory.", 'Its agents write it while they work. It is promoted to the Moot when the crew retires.'],
			empty: 'This crew has not learned any facts yet. Facts appear here as its agents discover things.'
		},
		{
			scope: 'person',
			title: 'Person',
			help: [
				'Person memory',
				'Facts remembered about you, shown only to you.',
				'They follow you into every crew of this Moot, exist only when the installer keeps facts about people, and are erased across the whole Moot when you ask.'
			],
			empty: 'Nothing is remembered about you.'
		}
	] as const;
	const scope = $derived<CrewScope | null>($selectedScope);

	let facts = $state<Fact[]>([]);
	let loading = $state(false);
	let error = $state<string | null>(null);

	async function load(current: CrewScope | null) {
		error = null;
		if (!current) {
			facts = [];
			return;
		}
		loading = true;
		try {
			const q = new URLSearchParams({ crew: current.crew, namespace: current.namespace });
			const res = await fetch(`${resolve('/api/kubemoot/crew-memory')}?${q}`);
			const data = await res.json();
			if (data.error) throw new Error(data.error);
			facts = (data.facts || []).sort((a: Fact, b: Fact) => b.usedAt.localeCompare(a.usedAt));
		} catch (e) {
			error = e instanceof Error ? e.message : 'Failed to load crew memory';
		} finally {
			loading = false;
		}
	}

	// Reload whenever the picked crew changes.
	$effect(() => {
		load(scope);
	});

	// Export: the operator builds the OMPI export; the control downloads it.
	const exportEndpoint = resolve('/api/kubemoot/crew-memory/export');
	const importEndpoint = resolve('/api/kubemoot/crew-memory/import');
	const personEndpoint = resolve('/api/kubemoot/crew-memory/person');

	const byScope = (s: Fact['scope']) => facts.filter((f) => (f.scope ?? 'crew') === s);
</script>

<div class="page">
	<div class="page-header">
		<PageTitle route="/crew-memory" />
		{#if scope}
			<div class="header-actions">
				<MemoryExport {scope} endpoint={exportEndpoint} hasFacts={byScope('crew').length > 0} />
				{#if byScope('moot').length > 0}
					<MemoryExport {scope} endpoint={exportEndpoint} hasFacts memoryScope="moot" />
				{/if}
				<MemoryImport {scope} endpoint={importEndpoint} onimported={() => load(scope)} />
				<MemoryImport {scope} endpoint={importEndpoint} memoryScope="moot" onimported={() => load(scope)} />
				<a class="button" href={personExportUrl(personEndpoint, scope)} download="my-memory.json">Download my memory</a>
			</div>
		{/if}
	</div>

	{#if error}<p class="error" role="alert"><ErrorReport message={error} /></p>{/if}

	{#if !scope}
		<div class="empty-state">Pick one crew in the top bar to see what it remembers.</div>
	{:else}
		{#if loading && facts.length === 0}
			<div class="card"><div class="empty-state">Loading...</div></div>
		{:else}
			{#each SECTIONS as section (section.scope)}
				{@const rows = byScope(section.scope)}
				<h2 class="scope">{section.title} <InfoPopover label={`About ${section.title} memory`} lines={section.help} /></h2>
				<div class="card">
					{#if rows.length === 0}
						<div class="empty-state">{section.empty}</div>
					{:else}
						<table>
							<thead>
								<tr><th>Topic</th><th>Key</th><th>Value</th><th>Learned by</th><th>Last used</th></tr>
							</thead>
							<tbody>
								{#each rows as f (f.scope + '.' + f.namespace + '.' + f.topic + '.' + f.key)}
									<tr>
										<td>{f.topic}</td>
										<td>{f.key}</td>
										<td class="val">{f.value}</td>
										<td>{f.learnedBy}</td>
										<td class="ts">{formatTimestamp(f.usedAt) || f.usedAt}</td>
									</tr>
								{/each}
							</tbody>
						</table>
					{/if}
				</div>
			{/each}
		{/if}
	{/if}
</div>

<style>
	.page { padding: 1.5rem; max-width: 1100px; }
	.header-actions { display: flex; align-items: center; gap: 0.5rem; }
	.scope { font-size: 1rem; margin: 1.25rem 0 0.5rem; color: var(--color-text); }
	a.button {
		display: inline-block; padding: 0.3rem 0.7rem; font-size: 0.8rem; text-decoration: none;
		background: var(--color-bg-tertiary); color: var(--color-text);
		border: 1px solid var(--color-border); border-radius: 0.375rem;
	}
	.page-header { display: flex; align-items: center; justify-content: space-between; gap: 1rem; }
	.card { background: var(--color-bg-secondary); border: 1px solid var(--color-border); border-radius: 0.5rem; overflow-x: auto; }
	table { width: 100%; border-collapse: collapse; font-size: 0.9rem; color: var(--color-text); }
	th, td { text-align: left; padding: 0.5rem 0.75rem; border-bottom: 1px solid var(--color-border); vertical-align: top; }
	th { color: var(--color-text-muted); font-weight: 600; font-size: 0.8rem; }
	tbody tr:last-child td { border-bottom: none; }
	.val { max-width: 420px; word-break: break-word; }
	.ts { white-space: nowrap; color: var(--color-text-muted); font-variant-numeric: tabular-nums; }
	.empty-state { color: var(--color-text-muted); text-align: center; padding: 2rem 1rem; }
	.error { color: var(--color-error); }
</style>
