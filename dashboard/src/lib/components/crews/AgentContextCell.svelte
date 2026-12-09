<script lang="ts">
	import { formatCount } from '#lib/context-figures.js';
	import type { AgentContextStatus } from '#lib/types/kubemoot.js';

	interface Props {
		/** The agent's context from the Crew status; undefined when the agent has reported none. */
		context?: AgentContextStatus;
	}

	let { context }: Props = $props();
</script>

{#if context}
	<div class="ctx">
		<span class="line"><span class="k">prompt</span> <span class="v">{formatCount(context.promptChars)}</span> chars</span>
		<span class="line"><span class="k">tools</span> <span class="v">{formatCount(context.toolChars)}</span> chars ({context.tools})</span>
		{#each context.models ?? [] as m (m.name)}
			<span class="line model">
				<span class="mono">{m.name}</span>
				last <span class="v">{formatCount(m.lastPromptTokens)}</span>,
				avg <span class="v">{formatCount(m.avgPromptTokens)}</span> tokens
				<span class="muted">({m.samples} {m.samples === 1 ? 'call' : 'calls'})</span>
			</span>
		{/each}
		{#if (context.models ?? []).length === 0}
			<span class="line muted">no token count from a model server yet</span>
		{/if}
	</div>
{:else}
	<span class="muted">not reported</span>
{/if}

<style>
	.ctx { display: flex; flex-direction: column; gap: 0.1rem; }
	.line { white-space: nowrap; }
	.k { color: var(--color-text-muted); }
	.v { font-variant-numeric: tabular-nums; }
	.mono { font-family: var(--font-mono); font-size: 0.75rem; }
	.model { color: var(--color-text); }
	.muted { color: var(--color-text-muted); }
</style>
