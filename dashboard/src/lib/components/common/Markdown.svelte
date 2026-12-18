<script lang="ts">
	import { renderMarkdown } from '#lib/markdown.js';

	interface Props {
		/** The markdown source. It is rendered with no raw HTML, no unsafe link and no image. */
		source: string;
		/** Each line break of the source is a line break on the page, as in a chat message. */
		breaks?: boolean;
		/** Only the inline marks, with no paragraph around them. */
		inline?: boolean;
		/** Draw no wrapper of its own: the page's own element around it styles the HTML. */
		bare?: boolean;
	}

	let { source, breaks = false, inline = false, bare = false }: Props = $props();

	// renderMarkdown writes safe HTML only (see markdown.ts), so inserting it is not an injection.
	const html = $derived(renderMarkdown(source, { breaks, inline }));
</script>

{#if bare}
	<!-- eslint-disable-next-line svelte/no-at-html-tags -->
	{@html html}
{:else}
	<div class="markdown">
		<!-- eslint-disable-next-line svelte/no-at-html-tags -->
		{@html html}
	</div>
{/if}

<style>
	.markdown {
		font-size: 0.85rem;
		line-height: 1.55;
		color: var(--color-text);
		overflow-wrap: break-word;
	}
	.markdown :global(code) { overflow-wrap: anywhere; }
	.markdown :global(h1),
	.markdown :global(h2),
	.markdown :global(h3),
	.markdown :global(h4) {
		margin: 1rem 0 0.4rem;
		font-weight: 600;
		line-height: 1.3;
	}
	.markdown :global(h1) { font-size: 1.1rem; }
	.markdown :global(h2) { font-size: 1rem; }
	.markdown :global(h3),
	.markdown :global(h4) { font-size: 0.9rem; }
	.markdown :global(p) { margin: 0.5rem 0; }
	.markdown :global(ul),
	.markdown :global(ol) { margin: 0.5rem 0; padding-left: 1.4rem; }
	.markdown :global(code) {
		font-family: var(--font-mono);
		font-size: 0.78rem;
		background: var(--color-bg-tertiary);
		padding: 0.05rem 0.3rem;
		border-radius: 0.25rem;
	}
	.markdown :global(pre) {
		background: var(--color-bg-tertiary);
		border: 1px solid var(--color-border);
		border-radius: 0.375rem;
		padding: 0.6rem 0.8rem;
		overflow-x: auto;
	}
	.markdown :global(pre code) { background: none; padding: 0; }
	.markdown :global(table) { border-collapse: collapse; margin: 0.5rem 0; }
	.markdown :global(th),
	.markdown :global(td) { border: 1px solid var(--color-border); padding: 0.3rem 0.6rem; text-align: left; }
	.markdown :global(a) { color: var(--color-primary); }
	.markdown :global(blockquote) {
		margin: 0.5rem 0;
		padding-left: 0.8rem;
		border-left: 3px solid var(--color-border);
		color: var(--color-text-muted);
	}
</style>
