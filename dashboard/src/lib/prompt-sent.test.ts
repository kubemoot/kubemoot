import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import type { PromptModule } from '#lib/types/kubemoot.js';
import { buildPromptView, parseLayers, trimCandidates, type PromptData } from './prompt-layers.js';
import { asSent, CHARS_PER_TOKEN, ESTIMATE_NOTE, estimateTokens, filterSent, ORDER_UNKNOWN, ORDER_UNVERIFIED, sentTotals, tokensLabel, turnKindOf } from './prompt-sent.js';

const OPERATOR = 'kubemoot';
const AGENT_NS = 'crew-a';

// The fixture is the operator's own: modules in, and the position each system file takes in system.txt, which
// the Go test (operator/internal/promptlayers/position_test.go) checks against the joined text. The dashboard
// sorts nothing; it reads the positions.
const FIXTURE_PATH = join(process.cwd(), '../operator/internal/promptlayers/testdata/system-join-order.json');
const haveFixture = existsSync(FIXTURE_PATH);

interface FixtureModule {
	name: string;
	file: string;
	layer: string;
	role?: string;
	order: number;
}
interface JoinFixture {
	modules: FixtureModule[];
	positions: Record<string, number>;
}

const SYSTEM = 'system';
const TURNS = [
	{ module: 'base-recheck', file: 'recheck.md', body: 'RECHECK-WORDS-HERE' },
	{ module: 'base-ratify', file: 'ratify.md', body: 'R' }
];

const bodyOf = (m: FixtureModule) => `body-${m.name}`;

function moduleOf(m: { name: string; file: string; layer: string; role?: string; use: string; order: number; body: string }): PromptModule {
	const agentSide = m.layer === 'crew' || m.layer === 'agent';
	return {
		apiVersion: 'kubemoot.ai/v1alpha1',
		kind: 'PromptModule',
		metadata: { name: m.name, namespace: agentSide ? AGENT_NS : OPERATOR, labels: { 'kubemoot.ai/layer': m.layer, ...(m.role ? { 'kubemoot.ai/role': m.role } : {}) } },
		spec: { file: m.file, use: m.use as 'system', order: m.order, content: m.body }
	};
}

interface Options {
	/** Leave the positions out, as an older operator's layers.json does. */
	positions?: boolean;
	/** The assembled system.txt; by default the bodies joined in the recorded order. */
	assembled?: string;
}

function fixture(fx: JoinFixture, options: Options = {}): { prompt: PromptData; assembled: string } {
	const withPositions = options.positions ?? true;
	const system = fx.modules.map((m) => ({ ...m, use: SYSTEM, body: bodyOf(m) }));
	const turns = TURNS.map((t) => ({ name: t.module, file: t.file, layer: 'base', role: undefined as string | undefined, use: 'turn', order: 100, body: t.body }));
	const all = [...system, ...turns];
	const sources = Object.fromEntries(
		all.map((m) => [m.file, { layer: m.layer, module: m.name, use: m.use, ...(m.role ? { role: m.role } : {}), ...(withPositions && m.use === SYSTEM ? { position: fx.positions[m.file] } : {}) }])
	);
	const layers = parseLayers(JSON.stringify(sources));
	// The expected system.txt: the bodies placed at the positions the Go fixture gives.
	const inPlace = [...fx.modules].sort((a, b) => fx.positions[a.file] - fx.positions[b.file]).map(bodyOf);
	const assembled = options.assembled ?? inPlace.join('\n\n');
	const data = Object.fromEntries(turns.map((t) => [t.file, t.body]));
	return {
		assembled,
		prompt: { configMapName: 'a-policy', namespace: AGENT_NS, operatorNamespace: OPERATOR, systemPrompt: assembled, keys: [], data, layers, modules: trimCandidates(all.map(moduleOf), layers.sources) }
	};
}

describe.skipIf(!haveFixture)('the order the system files are sent in', () => {
	const fx = haveFixture ? (JSON.parse(readFileSync(FIXTURE_PATH, 'utf8')) as JoinFixture) : { modules: [], positions: {} };
	const built = fixture(fx);
	const view = buildPromptView(built.prompt);

	it('numbers the system files by the position the operator recorded, which is the order of system.txt', () => {
		const [system] = asSent(view, built.assembled);
		expect(system.orderNote).toBeNull();
		expect(system.files.map((f) => f.number)).toEqual(Object.values(fx.positions).map((_, i) => i + 1));
		expect(system.files.map((f) => f.file.text).join('\n\n')).toBe(built.assembled);
		for (const row of system.files) expect(row.number).toBe(fx.positions[row.file.file]);
	});

	it('leaves the files unnumbered and says the order is unknown when the operator recorded no positions', () => {
		const old = buildPromptView(fixture(fx, { positions: false }).prompt);
		const [system] = asSent(old, built.assembled);
		expect(system.orderNote).toBe(ORDER_UNKNOWN);
		expect(system.files.every((f) => f.number === null)).toBe(true);
	});

	it('drops the numbers and says the order is unverified when the files joined are not the assembled prompt', () => {
		const [system] = asSent(view, 'a different system prompt');
		expect(system.orderNote).toBe(ORDER_UNVERIFIED);
		expect(system.files.every((f) => f.number === null)).toBe(true);
		expect(asSent(view, null)[0].orderNote).toBe(ORDER_UNVERIFIED);
	});

	it('groups the rest by when they are sent, and names a turn from its file', () => {
		const groups = asSent(view, built.assembled);
		expect(groups.map((g) => g.use)).toEqual(['system', 'turn']);
		expect(groups[1].files.map((f) => f.turnKind)).toEqual(['ratify', 'recheck']);
		expect(groups[1].note).toMatch(/not part of the system prompt/);
		expect(groups[1].files.map((f) => turnKindOf(f.file))).toEqual(['ratify', 'recheck']);
	});
});

// A small set with its positions written out: "second" holds position 2 and "first" position 1.
const SMALL: JoinFixture = {
	modules: [
		{ name: 'second', file: 'two.md', layer: 'crew', order: 1 },
		{ name: 'first', file: 'one.md', layer: 'base', order: 1 }
	],
	positions: { 'one.md': 1, 'two.md': 2 }
};
const small = fixture(SMALL);
const smallGroups = () => asSent(buildPromptView(small.prompt), small.assembled);

describe('the token estimate', () => {
	it('is characters over four, rounded up, and never negative', () => {
		expect(CHARS_PER_TOKEN).toBe(4);
		expect([0, 1, 4, 5, 400].map(estimateTokens)).toEqual([0, 1, 1, 2, 100]);
		expect(estimateTokens(-3)).toBe(0);
		expect(tokensLabel(1200)).toBe('about 1,200 tokens');
	});

	it('sizes each file and each group from the same estimate', () => {
		const groups = smallGroups();
		expect(groups[0].characters).toBe('body-first'.length + 'body-second'.length);
		expect(groups[0].tokens).toBe(estimateTokens(groups[0].characters));
		expect(groups[1].files.map((f) => f.tokens)).toEqual([1, 5]);
	});

	it('says a call carries the system prompt plus one turn file, smallest to largest', () => {
		const groups = smallGroups();
		const system = groups[0].tokens;
		expect(sentTotals(groups)).toContain(`about ${system + 1} to ${system + 5} tokens of instructions: the system prompt (${system}) plus one turn file (1 to 5)`);
		expect(sentTotals(groups)).toContain('Tool and schema files attach only to a call that uses them');
		expect(sentTotals(groups.filter((g) => g.use !== 'turn'))).toContain(`about ${system} tokens of instructions: the system prompt.`);
	});

	it('says the estimate is rougher for JSON schemas and text that is not English', () => {
		expect(ESTIMATE_NOTE).toMatch(/four characters per token/);
		expect(ESTIMATE_NOTE).toMatch(/JSON schemas/);
	});
});

describe('filterSent', () => {
	it('keeps the numbers when a filter keeps some files, and drops an empty group', () => {
		const kept = filterSent(smallGroups(), (f) => f.file === 'two.md');
		expect(kept).toHaveLength(1);
		expect(kept[0].files[0].number).toBe(2);
	});
});
