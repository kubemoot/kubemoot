<script lang="ts">
	import { InfoPopover } from '#lib/components/common/index.js';
	import { formatCount } from '#lib/context-figures.js';
	import type { CrewContextStatus } from '#lib/types/kubemoot.js';

	interface Props {
		/** The crew's summed context from the Crew status; undefined while no agent has reported. */
		context?: CrewContextStatus;
		/** How many agents the crew has, to say how many of them the sums cover. */
		agentCount?: number;
	}

	let { context, agentCount }: Props = $props();

	const HELP = [
		'Context',
		'What each agent sends to its model with every call: the system prompt and the tool definitions, in characters as the agent measured them.',
		'Tokens are what the model server counted for the prompt (usage.prompt_tokens), per model: the latest call and the mean of recent calls. They are never estimated, so a server that returns no usage shows none.',
		'The crew totals add the characters of the agents that reported; an agent that has not reported is not counted.'
	];
</script>

<span class="totals">
	<InfoPopover label="About context" lines={HELP} />
	{#if context}
		<span class="sum"><span class="k">Crew total</span>
			<span class="v">{formatCount(context.promptChars)}</span> prompt chars,
			<span class="v">{formatCount(context.toolChars)}</span> tool chars
			<span class="k">({context.reportingAgents}{agentCount === undefined ? '' : ` of ${agentCount}`} agents reporting)</span>
		</span>
	{:else}
		<span class="k">No agent has reported its context.</span>
	{/if}
</span>

<style>
	.totals { display: inline-flex; align-items: center; gap: 0.5rem; font-size: 0.8rem; font-weight: 400; text-transform: none; letter-spacing: 0; }
	.k { color: var(--color-text-muted); }
	.v { font-variant-numeric: tabular-nums; color: var(--color-text); }
</style>
