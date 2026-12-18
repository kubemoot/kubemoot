import { describe, expect, it } from 'vitest';
import type { PromptModule } from '#lib/types/kubemoot.js';
import { buildPromptView, LAYERS, parseLayers, trimCandidates, type PromptData } from './prompt-layers.js';
import { asSent, CHARS_PER_TOKEN, estimateTokens, filterSent, sentTotals, systemOrder, tokensLabel, turnKindOf } from './prompt-sent.js';

const OPERATOR = 'kubemoot';
const AGENT_NS = 'crew-a';

interface Spec {
	module: string;
	file: string;
	layer: string;
	use: string;
	order: number;
	body: string;
	role?: string;
}

// The fixture: system files across layers, a role file, equal orders, and one file of each other use.
const SPECS: Spec[] = [
	{ module: 'zz-base', file: 'a.md', layer: 'base', use: 'system', order: 50, body: 'BASE-A' },
	{ module: 'yy-base', file: 'b.md', layer: 'base', use: 'system', order: 10, body: 'BASE-B' },
	{ module: 'aa-base', file: 'c.md', layer: 'base', use: 'system', order: 10, body: 'BASE-C' },
	{ module: 'panel-role', file: 'role.md', layer: 'crew-archetype', use: 'system', order: 1, body: 'ROLE', role: 'coordinator' },
	{ module: 'panel-tone', file: 'tone.md', layer: 'crew-archetype', use: 'system', order: 5, body: 'TONE' },
	{ module: 'crew-voice', file: 'voice.md', layer: 'crew', use: 'system', order: 100, body: 'CREW' },
	{ module: 'agent-own', file: 'own.md', layer: 'agent', use: 'system', order: 100, body: 'AGENT' },
	{ module: 'base-recheck', file: 'recheck.md', layer: 'base', use: 'turn', order: 100, body: 'RECHECK-WORDS-HERE' },
	{ module: 'base-ratify', file: 'ratify.md', layer: 'base', use: 'turn', order: 100, body: 'R' },
	{ module: 'base-tool', file: 'search.md', layer: 'base', use: 'tool', order: 100, body: 'TOOL' },
	{ module: 'base-answer', file: 'answer.schema.json', layer: 'base', use: 'schema', order: 100, body: '{}' }
];

const rankOf = (s: Spec) => LAYERS.indexOf(s.layer as (typeof LAYERS)[number]) * 2 + (s.role ? 1 : 0);

/** An independent port of the operator's lessSystem (merge.go): the layer and role rank, spec.order, module, file. */
function operatorOrder(specs: Spec[]): Spec[] {
	return specs
		.filter((s) => s.use === 'system')
		.sort((a, b) => rankOf(a) - rankOf(b) || a.order - b.order || a.module.localeCompare(b.module) || a.file.localeCompare(b.file));
}

const moduleOf = (s: Spec): PromptModule => ({
	apiVersion: 'kubemoot.ai/v1alpha1',
	kind: 'PromptModule',
	metadata: { name: s.module, namespace: s.layer === 'crew' || s.layer === 'agent' ? AGENT_NS : OPERATOR, labels: { 'kubemoot.ai/layer': s.layer, ...(s.role ? { 'kubemoot.ai/role': s.role } : {}) } },
	spec: { file: s.file, use: s.use as 'system', order: s.order, content: s.body }
});

function fixture(specs: Spec[]): { prompt: PromptData; systemPrompt: string } {
	const layersJson = JSON.stringify(Object.fromEntries(specs.map((s) => [s.file, { layer: s.layer, module: s.module, use: s.use, ...(s.role ? { role: s.role } : {}) }])));
	const layers = parseLayers(layersJson);
	const systemPrompt = operatorOrder(specs).map((s) => s.body).join('\n\n');
	const data = Object.fromEntries(specs.filter((s) => s.use !== 'system').map((s) => [s.file, s.body]));
	return {
		systemPrompt,
		prompt: { configMapName: 'a-policy', namespace: AGENT_NS, operatorNamespace: OPERATOR, systemPrompt, keys: [], data, layers, modules: trimCandidates(specs.map(moduleOf), layers.sources) }
	};
}

describe('the order the system files are sent in', () => {
	const { prompt, systemPrompt } = fixture(SPECS);
	const view = buildPromptView(prompt);

	it('numbers the system files in the order of the assembled system.txt', () => {
		const numbered = asSent(view)[0].files.map((f) => f.file.text);
		expect(numbered.join('\n\n')).toBe(systemPrompt);
		expect(systemOrder(view).map((f) => f.text)).toEqual(systemPrompt.split('\n\n'));
	});

	it('puts the base first and the agent last, a file with no role before a role file, then order, module and file', () => {
		const order = asSent(view)[0].files.map((f) => f.file.file);
		expect(order).toEqual(['c.md', 'b.md', 'a.md', 'tone.md', 'role.md', 'voice.md', 'own.md']);
		expect(asSent(view)[0].files.map((f) => f.number)).toEqual([1, 2, 3, 4, 5, 6, 7]);
	});

	it('groups the rest by when they are sent: turn, tool, schema', () => {
		expect(asSent(view).map((g) => g.use)).toEqual(['system', 'turn', 'tool', 'schema']);
		expect(asSent(view)[1].files.map((f) => f.turnKind)).toEqual(['ratify', 'recheck']);
		expect(asSent(view)[1].note).toMatch(/not part of the system prompt/);
		expect(asSent(view)[0].files.every((f) => f.turnKind === null)).toBe(true);
	});
});

describe('the token estimate', () => {
	it('is characters over four, rounded up, and never negative', () => {
		expect(CHARS_PER_TOKEN).toBe(4);
		expect([0, 1, 4, 5, 400].map(estimateTokens)).toEqual([0, 1, 1, 2, 100]);
		expect(estimateTokens(-3)).toBe(0);
		expect(tokensLabel(1200)).toBe('about 1,200 tokens');
	});

	it('sizes each file and each group from the same estimate', () => {
		const groups = asSent(buildPromptView(fixture(SPECS).prompt));
		expect(groups[0].characters).toBe(35);
		expect(groups[0].tokens).toBe(estimateTokens(groups[0].characters));
		expect(groups[1].files.map((f) => f.tokens)).toEqual([1, 5]);
	});

	it('says a call carries the system prompt plus one turn file, smallest to largest', () => {
		const groups = asSent(buildPromptView(fixture(SPECS).prompt));
		const system = groups[0].tokens;
		expect(sentTotals(groups)).toContain(`about ${system + 1} to ${system + 5} tokens of instructions: the system prompt (${system}) plus one turn file (1 to 5)`);
		expect(sentTotals(groups)).toContain('Tool and schema files attach only to a call that uses them');
		expect(sentTotals(groups.filter((g) => g.use !== 'turn'))).toContain(`about ${system} tokens of instructions: the system prompt.`);
	});
});

describe('turnKindOf and filterSent', () => {
	const groups = asSent(buildPromptView(fixture(SPECS).prompt));

	it('names the turn from the file name', () => {
		expect(groups[1].files.map((f) => turnKindOf(f.file))).toEqual(['ratify', 'recheck']);
	});

	it('keeps the numbers when a filter keeps some files, and drops an empty group', () => {
		const kept = filterSent(groups, (f) => f.file === 'role.md');
		expect(kept).toHaveLength(1);
		expect(kept[0].files[0].number).toBe(5);
	});
});
