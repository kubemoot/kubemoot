<script lang="ts">
	import { resolve } from '$app/paths';
	import { byPrecedence, filterGroups, keepsFile, LAYER_LABELS, LAYER_OWNERS, promptSummary, USE_MEANINGS, type PromptFileView, type PromptGroup, type PromptView } from '#lib/prompt-layers.js';
	import { asSent, ESTIMATE_NOTE, fileTokens, filterSent, layerOfFile, sentTotals, tokensLabel, USE_FILTERS, type SentFile, type UseFilter } from '#lib/prompt-sent.js';
	import { onMount } from 'svelte';
	import { isFlag, isText, oneOf, StickyChoice } from '#lib/sticky-choice.svelte.js';
	import InfoPopover from '../common/InfoPopover.svelte';
	import PromptText from './PromptText.svelte';

	interface Props {
		view: PromptView;
		/** The assembled system.txt, kept reachable as the other view; null when the agent has none. */
		systemPrompt: string | null;
		configMapName: string;
	}

	let { view, systemPrompt, configMapName }: Props = $props();

	// The views: the order the files are sent, the layers most specific first, and the assembled system prompt.
	const VIEWS = [
		{ id: 'sent', label: 'As sent' },
		{ id: 'layer', label: 'By layer' },
		{ id: 'assembled', label: 'Assembled system prompt' }
	] as const;
	type ViewId = (typeof VIEWS)[number]['id'];

	// What a viewer chooses stays as they left it; the defaults show everything, as sent.
	const viewChoice = new StickyChoice<ViewId>('prompt-view', 'sent', oneOf(VIEWS.map((v) => v.id)));
	const useChoice = new StickyChoice<UseFilter>('prompt-use', 'all', oneOf(USE_FILTERS));
	const replacedOnly = new StickyChoice('prompt-replaced-only', false, isFlag);
	const nameFilter = new StickyChoice('prompt-file-name', '', isText);
	onMount(() => {
		viewChoice.restore();
		useChoice.restore();
		replacedOnly.restore();
		nameFilter.restore();
	});

	const filter = $derived({ replacedOnly: replacedOnly.value, name: nameFilter.value, use: useChoice.value });
	const shown = $derived(filterGroups(byPrecedence(view.groups), filter));
	const everySent = $derived(asSent(view, systemPrompt));
	const sent = $derived(filterSent(everySent, (f) => keepsFile(f, filter)));
	const summary = $derived(promptSummary(view));
	const totals = $derived(sentTotals(everySent));

	// What is open is held here by a stable id (the view, the group, then the file), never by the data, so a
	// refreshed object keeps every group and file as the person left it. The system group and every layer but the
	// base start open.
	let groupOpen = $state<Record<string, boolean>>({});
	let fileOpen = $state<Record<string, boolean>>({});
	const groupKey = (g: PromptGroup) => `layer/${g.layer}/${g.role ?? ''}`;

	const heading = (g: PromptGroup) => (g.role ? `${LAYER_LABELS[g.layer]}, role ${g.role}` : LAYER_LABELS[g.layer]);

	/** The module's own page; a module of a namespace the person may not read answers 404 there. */
	const moduleHref = (f: PromptFileView) => `${resolve('/promptmodules/[name]', { name: f.module })}?namespace=${f.moduleNamespace ?? ''}`;

	function replacedLine(f: PromptFileView): string | null {
		const [first, ...more] = f.replaced;
		if (!first) return null;
		const layer = first.role ? `${LAYER_LABELS[first.layer]}, role ${first.role}` : LAYER_LABELS[first.layer];
		const tail = more.length > 0 ? ` and ${more.length} more below it` : '';
		return `Replaced ${first.module} of the ${layer} layer${tail}`;
	}

	const pickView = (event: Event) => viewChoice.set((event.currentTarget as HTMLSelectElement).value as ViewId);
	const pickUse = (event: Event) => useChoice.set((event.currentTarget as HTMLSelectElement).value as UseFilter);
</script>

{#snippet fileRow(file: PromptFileView, key: string, row: SentFile | null)}
	{@const replaced = replacedLine(file)}
	<details class="file" open={fileOpen[key] ?? false} ontoggle={(e) => (fileOpen[key] = e.currentTarget.open)}>
		<summary>
			{#if row?.number}<span class="number">{row.number}.</span>{/if}
			<span class="file-name">{file.label}</span>
			{#if row}<span class="use layer-chip">{layerOfFile(file)}</span>{/if}
			{#if row?.turnKind}<span class="use">turn: {row.turnKind}</span>{:else if !row}<span class="use use-{file.use}">{file.use}</span>{/if}
			{#if file.legacy}<span class="use">legacy module</span>{/if}
			{#if file.replaced[0]}<span class="use replaces">replaces {file.replaced[0].module}</span>{/if}
			<span class="use tokens">{tokensLabel(fileTokens(file))}</span>
		</summary>
		<div class="file-body">
			<p class="meta">
				From module <a class="mono" href={moduleHref(file)}>{file.module}</a>
				{#if replaced}<span class="replaced">{replaced}.</span>{/if}
			</p>
			{#if file.description}<p class="meta">{file.description}</p>{/if}
			{#if file.placeholders.length > 0}<p class="meta">Placeholders: <code>{file.placeholders.join(', ')}</code></p>{/if}
			{#if file.marker.length > 0}<p class="meta">Markers the runtime matches: <code>{file.marker.join(', ')}</code></p>{/if}
			{#if file.text === null}
				<p class="empty">The text of this file could not be read.</p>
			{:else}
				<PromptText text={file.text} json={file.format === 'json'} />
			{/if}
		</div>
	</details>
{/snippet}

<div class="prompt-files">
	<div class="switch">
		<label class="pick">View
			<select value={viewChoice.value} onchange={pickView} aria-label="Prompt view">
				{#each VIEWS as v (v.id)}<option value={v.id}>{v.label}</option>{/each}
			</select>
		</label>
		<InfoPopover
			label="About the prompt files"
			lines={[
				'The prompt is a set of files merged from six layers, most general first. A file of a later layer replaces a file of the same name in an earlier one.',
				...Object.entries(USE_MEANINGS).map(([use, meaning]) => `${use}: ${meaning}`)
			]}
		/>
	</div>

	{#each view.problems as problem (problem)}
		<p class="problem">{problem}</p>
	{/each}

	{#if viewChoice.value === 'assembled'}
		{#if systemPrompt !== null}
			<p class="source">From ConfigMap <code>{configMapName}</code>, key <code>system.txt</code>: the files whose use is system, joined in layer order ({systemPrompt.length.toLocaleString()} characters).</p>
			<pre class="assembled system-text">{systemPrompt}</pre>
		{:else}
			<p class="empty">The ConfigMap holds no system.txt.</p>
		{/if}
	{:else if view.groups.length === 0}
		<p class="empty">The agent's ConfigMap records no prompt files, so there is nothing to group by layer.</p>
	{:else}
		{#if viewChoice.value === 'sent'}
			<p class="totals">{totals} <InfoPopover label="About the token estimates" lines={[ESTIMATE_NOTE]} /></p>
		{:else}
			<p class="summary">{summary}</p>
		{/if}
		<div class="filters">
			<label class="check"><input type="checkbox" checked={replacedOnly.value} onchange={(e) => replacedOnly.set(e.currentTarget.checked)} /> Replaced only</label>
			<label class="pick">Use
				<select value={useChoice.value} onchange={pickUse} aria-label="Use">
					{#each USE_FILTERS as u (u)}<option value={u}>{u === 'all' ? 'All' : u}</option>{/each}
				</select>
			</label>
			<input
				class="name-filter"
				type="search"
				aria-label="Filter files by name"
				placeholder="Filter by file name"
				value={nameFilter.value}
				oninput={(e) => nameFilter.set(e.currentTarget.value)}
			/>
		</div>
		{#if (viewChoice.value === 'sent' ? sent : shown).length === 0}<p class="empty">No file matches the filter.</p>{/if}
		{#if viewChoice.value === 'sent'}
			{#each sent as group (group.use)}
				{@const gKey = `sent/${group.use}`}
				<details class="group sent-group" open={groupOpen[gKey] ?? group.use === 'system'} ontoggle={(e) => (groupOpen[gKey] = e.currentTarget.open)}>
					<summary class="group-title">
						{group.title}
						<span class="count">{group.files.length}</span>
						<span class="count tokens">{tokensLabel(group.tokens)}</span>
					</summary>
					{#if group.note}<p class="meta note">{group.note}</p>{/if}
					{#if group.orderNote}<p class="meta note order-note">{group.orderNote}</p>{/if}
					{#if group.use === 'system'}<p class="meta note">{group.files.length} {group.files.length === 1 ? 'file' : 'files'}, {group.characters.toLocaleString()} characters, {tokensLabel(group.tokens)}.{group.orderNote ? "" : " Numbered in the order they are joined into the system prompt."}</p>{/if}
					{#each group.files as row (row.file.file)}
						{@render fileRow(row.file, `${gKey}/${row.file.file}`, row)}
					{/each}
				</details>
			{/each}
		{:else}
			{#each shown as group (groupKey(group))}
				{@const gKey = groupKey(group)}
				<details class="group" open={groupOpen[gKey] ?? group.layer !== 'base'} ontoggle={(e) => (groupOpen[gKey] = e.currentTarget.open)}>
					<summary class="group-title">
						{heading(group)}
						<span class="count">{group.files.length}</span>
						<!-- The help icon must not fold the group it sits in. -->
						<span role="presentation" onclick={(e) => e.preventDefault()}>
							<InfoPopover label="About the {heading(group)} layer" lines={[LAYER_OWNERS[group.layer]]} />
						</span>
					</summary>
					{#each group.files as file (file.file)}
						{@render fileRow(file, `${gKey}/${file.file}`, null)}
					{/each}
				</details>
			{/each}
		{/if}
	{/if}
</div>

<style>
	.prompt-files { display: flex; flex-direction: column; gap: 0.75rem; }
	.switch { display: flex; align-items: center; gap: 0.4rem; flex-wrap: wrap; }
	.pick { display: inline-flex; align-items: center; gap: 0.4rem; font-size: 0.8rem; }
	.pick select { font: inherit; font-size: 0.8rem; padding: 0.25rem 0.5rem; border: 1px solid var(--color-border); border-radius: 0.375rem; background: var(--color-bg-secondary); color: var(--color-text); }
	.totals { margin: 0; font-size: 0.85rem; font-weight: 500; }
	.note { margin: 0 0 0.4rem 0.5rem; }
	.number { font-family: var(--font-mono); font-size: 0.8rem; color: var(--color-text-muted); }
	.seg {
		font: inherit;
		font-size: 0.8rem;
		padding: 0.3rem 0.75rem;
		border: 1px solid var(--color-border);
		border-radius: 0.375rem;
		background: var(--color-bg-secondary);
		color: var(--color-text);
		cursor: pointer;
	}
	.seg.on { background: var(--color-bg-tertiary); border-color: var(--color-primary); }
	.problem { margin: 0; font-size: 0.8rem; color: var(--color-warning, #f59e0b); }
	.source, .empty { margin: 0; font-size: 0.8rem; color: var(--color-text-muted); }
	.summary { margin: 0; font-size: 0.85rem; font-weight: 500; }
	.filters { display: flex; align-items: center; gap: 1rem; flex-wrap: wrap; }
	.check { display: inline-flex; align-items: center; gap: 0.4rem; font-size: 0.8rem; cursor: pointer; }
	.name-filter { font: inherit; font-size: 0.8rem; padding: 0.3rem 0.6rem; border: 1px solid var(--color-border); border-radius: 0.375rem; background: var(--color-bg-secondary); color: var(--color-text); min-width: 14rem; }
	.group { margin-bottom: 0.4rem; }
	.group > :global(.file) { margin-left: 0.5rem; }
	.group-title { display: flex; align-items: center; gap: 0.5rem; margin: 0.5rem 0 0.4rem; font-size: 0.85rem; font-weight: 600; cursor: pointer; }
	.replaces { color: var(--color-primary); border-color: var(--color-primary); }
	.count { font-size: 0.7rem; color: var(--color-text-muted); background: var(--color-bg-tertiary); padding: 0.05rem 0.5rem; border-radius: 999px; }
	.file { border: 1px solid var(--color-border); border-radius: 0.375rem; margin-bottom: 0.4rem; background: var(--color-bg-secondary); }
	.file > summary { display: flex; align-items: center; gap: 0.6rem; padding: 0.5rem 0.75rem; cursor: pointer; }
	.file-name { font-family: var(--font-mono); font-size: 0.8rem; }
	.use { font-size: 0.7rem; padding: 0.05rem 0.5rem; border-radius: 999px; background: var(--color-bg-tertiary); color: var(--color-text-muted); border: 1px solid var(--color-border); }
	.file-body { padding: 0.25rem 0.9rem 0.8rem; border-top: 1px solid var(--color-border); }
	.meta { margin: 0.4rem 0; font-size: 0.8rem; color: var(--color-text-muted); }
	.meta code, .source code { font-family: var(--font-mono); font-size: 0.75rem; }
	.meta a { color: var(--color-primary); text-decoration: none; }
	.meta a:hover { text-decoration: underline; }
	.mono { font-family: var(--font-mono); }
	.replaced { margin-left: 0.5rem; }
	.assembled {
		font-family: var(--font-mono);
		font-size: 0.78rem;
		line-height: 1.5;
		background: var(--color-bg-tertiary);
		border: 1px solid var(--color-border);
		border-radius: 0.375rem;
		padding: 0.75rem 1rem;
		white-space: pre-wrap;
		word-break: break-word;
		max-height: 60vh;
		overflow-y: auto;
		margin: 0;
	}
</style>
