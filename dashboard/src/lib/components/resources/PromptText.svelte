<script lang="ts">
	import { isAdlText } from '#lib/prompt-frontmatter.js';
	import Markdown from '../common/Markdown.svelte';

	interface Props {
		text: string;
		/** A JSON file is code, not prose. */
		json?: boolean;
	}

	let { text, json = false }: Props = $props();

	// ADL is one statement to a line: markdown would run the lines together, so it stays as written.
	const asLines = $derived(json || isAdlText(text));
</script>

{#if asLines}
	<pre class="lines" class:file-json={json}>{text}</pre>
{:else}
	<Markdown source={text} />
{/if}

<style>
	.lines {
		font-family: var(--font-mono);
		font-size: 0.78rem;
		line-height: 1.5;
		background: var(--color-bg-tertiary);
		border: 1px solid var(--color-border);
		border-radius: 0.375rem;
		padding: 0.75rem 1rem;
		white-space: pre-wrap;
		overflow-wrap: break-word;
		max-height: 60vh;
		overflow-y: auto;
		margin: 0;
	}
</style>
