import { render } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import AgentContextCell from './AgentContextCell.svelte';
import type { AgentContextStatus } from '#lib/types/kubemoot.js';

const reported: AgentContextStatus = {
	promptChars: 3120,
	toolChars: 18455,
	tools: 12,
	models: [{ name: 'qwen3:14b', lastPromptTokens: 5210, avgPromptTokens: 4987, samples: 8 }]
};

describe('AgentContextCell', () => {
	it('shows the prompt and tool characters and the tool count', () => {
		const { container } = render(AgentContextCell, { props: { context: reported } });
		expect(container.textContent).toContain('prompt 3,120 chars');
		expect(container.textContent).toContain('tools 18,455 chars (12)');
	});

	it('shows the last and average prompt tokens per model with the number of calls', () => {
		const { container } = render(AgentContextCell, { props: { context: reported } });
		const text = container.textContent ?? '';
		expect(text).toContain('qwen3:14b');
		expect(text).toContain('last 5,210');
		expect(text).toContain('avg 4,987 tokens');
		expect(text).toContain('(8 calls)');
	});

	it('says one call in the singular', () => {
		const one = { ...reported, models: [{ name: 'm', lastPromptTokens: 9, avgPromptTokens: 9, samples: 1 }] };
		const { container } = render(AgentContextCell, { props: { context: one } });
		expect(container.textContent).toContain('(1 call)');
	});

	it('shows sizes without token figures when no server has returned usage', () => {
		const { container } = render(AgentContextCell, { props: { context: { promptChars: 10, toolChars: 0, tools: 0 } } });
		const text = container.textContent ?? '';
		expect(text).toContain('prompt 10 chars');
		expect(text).toContain('no token count from a model server yet');
		expect(text).not.toMatch(/last \d/);
	});

	it('claims no figure for an agent that has not reported', () => {
		const { container } = render(AgentContextCell, {});
		expect(container.textContent?.trim()).toBe('not reported');
		expect(container.textContent).not.toMatch(/\d/);
	});
});
