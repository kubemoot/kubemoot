import { describe, expect, it } from 'vitest';
import { contextOfAgent, formatCount } from './context-figures.js';

describe('contextOfAgent', () => {
	const agents = [
		{ name: 'a', context: { promptChars: 1, toolChars: 2, tools: 3 } },
		{ name: 'b' }
	];
	it('finds the context by agent name', () => {
		expect(contextOfAgent(agents, 'a')?.toolChars).toBe(2);
	});
	it('is undefined for an agent that reported none, an unknown agent, or no list', () => {
		expect(contextOfAgent(agents, 'b')).toBeUndefined();
		expect(contextOfAgent(agents, 'zzz')).toBeUndefined();
		expect(contextOfAgent(undefined, 'a')).toBeUndefined();
	});
});

describe('formatCount', () => {
	it('separates thousands', () => {
		expect(formatCount(18455)).toBe('18,455');
		expect(formatCount(7)).toBe('7');
	});
});
