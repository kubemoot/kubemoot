import type { AgentContextStatus, CrewAgentStatus } from '#lib/types/kubemoot.js';

/** The Crew status context of one agent, by the agent's name; undefined when it reported none. */
export function contextOfAgent(
	agents: readonly CrewAgentStatus[] | undefined,
	name: string
): AgentContextStatus | undefined {
	return agents?.find((a) => a.name === name)?.context;
}

/** A count with thousands separators, so 18455 reads as 18,455. */
export function formatCount(n: number): string {
	return n.toLocaleString('en-US');
}
