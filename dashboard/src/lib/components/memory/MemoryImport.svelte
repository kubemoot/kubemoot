<script lang="ts">
	import { tooltip } from '#lib/tooltip.js';
	import { ACTIONS } from '#lib/action-definitions.js';
	import type { CrewScope } from '#lib/crewScope.js';
	import { importSummary, postImport, refusals, type MemoryImportReport } from '#lib/crew-memory-import.js';

	interface Props {
		scope: CrewScope;
		/** The dashboard's import route. */
		endpoint: string;
		/** Which scope is imported into: the crew's own, or the Moot's shared facts. */
		memoryScope?: 'crew' | 'moot';
		/** Called after a real import, so the page can show the new facts. */
		onimported?: () => void;
		/** Replaceable so a test can answer without a network. */
		fetchFn?: typeof fetch;
	}

	let { scope, endpoint, memoryScope = 'crew', onimported, fetchFn = fetch }: Props = $props();

	let input: HTMLInputElement | undefined = $state();
	let file = $state<File | null>(null);
	let preview = $state<MemoryImportReport | null>(null);
	let done = $state<MemoryImportReport | null>(null);
	let error = $state<string | null>(null);
	let busy = $state(false);

	const label = $derived(memoryScope === 'moot' ? 'Import Moot' : 'Import');
	const tip = $derived(memoryScope === 'moot' ? ACTIONS.importMootMemory : ACTIONS.importMemory);
	const shown = $derived(done ?? preview);

	function reset() {
		file = null;
		preview = null;
		done = null;
		error = null;
		if (input) input.value = '';
	}

	// A file is first read as a dry run: the person sees the counts before anything is written.
	async function choose() {
		const picked = input?.files?.[0] ?? null;
		reset();
		if (!picked) return;
		file = picked;
		await run(true);
	}

	async function run(dryRun: boolean) {
		if (!file) return;
		busy = true;
		error = null;
		try {
			const report = await postImport(fetchFn, endpoint, scope, file, { dryRun, memoryScope });
			if (dryRun) preview = report;
			else {
				done = report;
				preview = null;
				onimported?.();
			}
		} catch (e) {
			error = e instanceof Error ? e.message : 'Import failed';
		} finally {
			busy = false;
		}
	}
</script>

<div class="import">
	<input bind:this={input} type="file" accept=".zip,.json,application/zip,application/json" hidden onchange={choose} aria-label={`Choose an OMPI export to import into ${memoryScope === 'moot' ? 'the Moot' : 'this crew'}`} />
	<button type="button" onclick={() => input?.click()} disabled={busy} use:tooltip={tip}>{label}</button>
	{#if error}<span class="error" role="alert">{error}</span>{/if}
	{#if shown}
		<span class="note" role="status">{importSummary(shown)}</span>
		{#if preview && preview.counts.accepted + preview.counts.replaced > 0}
			<button type="button" onclick={() => run(false)} disabled={busy}>Confirm import</button>
		{/if}
		{#if preview}<button type="button" onclick={reset} disabled={busy}>Cancel</button>{/if}
		{#if refusals(shown).length > 0}
			<ul class="refused">
				{#each refusals(shown) as r (r.identifier)}<li><code>{r.identifier}</code>: {r.reason}</li>{/each}
			</ul>
		{/if}
	{/if}
</div>

<style>
	.import { display: flex; align-items: center; flex-wrap: wrap; gap: 0.75rem; }
	.note { color: var(--color-text-muted); font-size: 0.8rem; }
	.error { color: var(--color-error, #b3261e); font-size: 0.8rem; }
	.refused { flex-basis: 100%; margin: 0; padding-left: 1.2rem; font-size: 0.8rem; color: var(--color-text-muted); }
	button {
		display: inline-block; padding: 0.3rem 0.7rem; cursor: pointer; font-size: 0.8rem;
		background: var(--color-bg-tertiary); color: var(--color-text);
		border: 1px solid var(--color-border); border-radius: 0.375rem;
	}
	button:disabled { opacity: 0.5; cursor: not-allowed; }
</style>
