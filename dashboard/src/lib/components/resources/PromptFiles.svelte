<script lang="ts">
	import { resolve } from '$app/paths';
	import { LAYER_LABELS, LAYER_OWNERS, USE_MEANINGS, type PromptFileView, type PromptGroup, type PromptView } from '#lib/prompt-layers.js';
	import InfoPopover from '../common/InfoPopover.svelte';
	import Markdown from '../common/Markdown.svelte';

	interface Props {
		view: PromptView;
		/** The assembled system.txt, kept reachable as the other view; null when the agent has none. */
		systemPrompt: string | null;
		configMapName: string;
	}

	let { view, systemPrompt, configMapName }: Props = $props();

	let showAssembled = $state(false);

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
</script>

<div class="prompt-files">
	<div class="switch" role="group" aria-label="Prompt view">
		<button type="button" class="seg" class:on={!showAssembled} aria-pressed={!showAssembled} onclick={() => (showAssembled = false)}>Files by layer</button>
		<button type="button" class="seg" class:on={showAssembled} aria-pressed={showAssembled} onclick={() => (showAssembled = true)}>Assembled system prompt</button>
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

	{#if showAssembled}
		{#if systemPrompt !== null}
			<p class="source">From ConfigMap <code>{configMapName}</code>, key <code>system.txt</code>: the files whose use is system, joined in layer order ({systemPrompt.length.toLocaleString()} characters).</p>
			<pre class="assembled system-text">{systemPrompt}</pre>
		{:else}
			<p class="empty">The ConfigMap holds no system.txt.</p>
		{/if}
	{:else if view.groups.length === 0}
		<p class="empty">The agent's ConfigMap records no prompt files, so there is nothing to group by layer.</p>
	{:else}
		{#each view.groups as group (`${group.layer}/${group.role ?? ''}`)}
			<section class="group">
				<h3 class="group-title">
					{heading(group)}
					<span class="count">{group.files.length}</span>
					<InfoPopover label="About the {heading(group)} layer" lines={[LAYER_OWNERS[group.layer]]} />
				</h3>
				{#each group.files as file (file.file)}
					{@const replaced = replacedLine(file)}
					<details class="file">
						<summary>
							<span class="file-name">{file.label}</span>
							<span class="use use-{file.use}">{file.use}</span>
							{#if file.legacy}<span class="use">legacy module</span>{/if}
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
							{:else if file.format === 'json'}
								<pre class="assembled file-json">{file.text}</pre>
							{:else}
								<Markdown source={file.text} />
							{/if}
						</div>
					</details>
				{/each}
			</section>
		{/each}
	{/if}
</div>

<style>
	.prompt-files { display: flex; flex-direction: column; gap: 0.75rem; }
	.switch { display: flex; align-items: center; gap: 0.4rem; flex-wrap: wrap; }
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
	.group-title { display: flex; align-items: center; gap: 0.5rem; margin: 0.5rem 0 0.4rem; font-size: 0.85rem; font-weight: 600; }
	.count { font-size: 0.7rem; color: var(--color-text-muted); background: var(--color-bg-tertiary); padding: 0.05rem 0.5rem; border-radius: 999px; }
	.file { border: 1px solid var(--color-border); border-radius: 0.375rem; margin-bottom: 0.4rem; background: var(--color-bg-secondary); }
	summary { display: flex; align-items: center; gap: 0.6rem; padding: 0.5rem 0.75rem; cursor: pointer; }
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
