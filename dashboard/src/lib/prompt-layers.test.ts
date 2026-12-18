import { describe, expect, it } from 'vitest';
import type { PromptModule } from '#lib/types/kubemoot.js';
import {
	buildPromptView,
	byPrecedence,
	filterGroups,
	layerPhrase,
	promptSummary,
	candidateOf,
	layerNamespace,
	parseLayers,
	trimCandidates,
	type LayerSource,
	type PromptCandidate,
	type PromptData
} from './prompt-layers.js';
import { layerOfModule } from './prompt-users.js';

const RECHECK = 'recheck.md';
const OPERATOR = 'kubemoot';
const CREW_NS = 'pilot';

function module(name: string, layer: string | undefined, spec: PromptModule['spec'], extra: Record<string, string> = {}, namespace = OPERATOR): PromptModule {
	const labels = { ...(layer ? { 'kubemoot.ai/layer': layer } : {}), ...extra };
	return { apiVersion: 'kubemoot.ai/v1alpha1', kind: 'PromptModule', metadata: { name, namespace, labels }, spec };
}

const BASE_RECHECK = module('kubemoot-base-recheck-md', 'base', { file: RECHECK, use: 'turn', content: '---\nname: recheck\ndescription: "The end of a recheck"\nuse: turn\nplaceholders: ["asker"]\nmarker: ["[RECHECK]"]\n---\n\n[RECHECK] ${asker} asked.' });
const CREW_RECHECK = module('my-recheck', 'crew', { file: RECHECK, use: 'turn', content: '[RECHECK] other words' }, {}, CREW_NS);

function prompt(layersJson: string | null, modules: PromptModule[], data: Record<string, string> = {}): PromptData {
	const layers = parseLayers(layersJson);
	return { configMapName: 'a-policy', namespace: CREW_NS, operatorNamespace: OPERATOR, systemPrompt: 'x', keys: Object.keys(data), data, layers: layersJson === null ? null : layers, modules: trimCandidates(modules, layers.sources) };
}

describe('parseLayers', () => {
	it('reads each entry with its layer, module, use and role', () => {
		const raw = JSON.stringify({
			'ratify.md': { layer: 'crew-archetype', module: 'panel-ratify', use: 'turn', role: 'coordinator' },
			'careful-worker.md': { layer: 'base', module: 'kubemoot-base-careful-worker-md', use: 'system' }
		});
		const { sources, problem } = parseLayers(raw);
		expect(problem).toBeNull();
		expect(sources.map((s) => s.file)).toEqual(['careful-worker.md', 'ratify.md']);
		expect(sources[1]).toEqual({ file: 'ratify.md', layer: 'crew-archetype', module: 'panel-ratify', use: 'turn', role: 'coordinator' });
	});

	it.each([null, undefined, '', '  '])('reads %j as no layers and no problem', (raw) => {
		expect(parseLayers(raw)).toEqual({ sources: [], problem: null });
	});

	it('says so when the text is not JSON', () => {
		const r = parseLayers('{not json');
		expect(r.sources).toEqual([]);
		expect(r.problem).toMatch(/not valid JSON/);
	});

	it.each(['[]', '"text"', '7', 'null'])('says so when the JSON %s is not an object', (raw) => {
		expect(parseLayers(raw).problem).toMatch(/not an object/);
	});

	it('keeps the entries it can read and counts the ones it cannot', () => {
		const raw = JSON.stringify({
			'a.md': { layer: 'base', module: 'm' },
			'b.md': { layer: 'nonsense', module: 'm' },
			'c.md': 'text',
			'd.md': { layer: 'moot' },
			'e.md': null
		});
		const r = parseLayers(raw);
		expect(r.sources.map((s) => s.file)).toEqual(['a.md']);
		expect(r.problem).toBe('4 entries of layers.json could not be read and are left out.');
	});

	it('reads an unknown use as system and says "entry" for one skipped', () => {
		const r = parseLayers(JSON.stringify({ 'a.md': { layer: 'base', module: 'm', use: 'odd' }, 'b.md': 5 }));
		expect(r.sources[0].use).toBe('system');
		expect(r.problem).toBe('1 entry of layers.json could not be read and is left out.');
	});
});

describe('candidateOf', () => {
	it('reads layer, role, archetype and agent from the labels', () => {
		const c = candidateOf(module('m', 'crew-archetype', { file: 'x.md', use: 'turn', order: 5 }, { 'kubemoot.ai/role': 'coordinator', 'kubemoot.ai/archetype': 'panel' }));
		expect(c).toMatchObject({ file: 'x.md', layer: 'crew-archetype', role: 'coordinator', archetype: 'panel', use: 'turn', order: 5 });
	});

	it('takes a module with no label for a crew module, and one with no file for a legacy system file', () => {
		const c = candidateOf(module('old', undefined, { content: 'text', use: 'turn' }));
		expect(c).toMatchObject({ layer: 'crew', file: 'legacy/old.md', use: 'system', order: 100 });
	});

	it('takes an unknown layer label for the crew layer', () => {
		expect(layerOfModule(module('m', 'surprise', { file: 'a.md' }))).toBe('crew');
	});
});

describe('trimCandidates', () => {
	it('keeps the text only of the modules layers.json names', () => {
		const sources: LayerSource[] = [{ file: RECHECK, layer: 'crew', module: 'my-recheck', use: 'turn' }];
		const out = trimCandidates([BASE_RECHECK, CREW_RECHECK], sources);
		expect(out.find((c) => c.module === 'my-recheck')?.content).toBe('[RECHECK] other words');
		expect(out.find((c) => c.layer === 'base')?.content).toBeUndefined();
	});
});

describe('buildPromptView', () => {
	const layersJson = JSON.stringify({
		'careful-worker.md': { layer: 'base', module: 'kubemoot-base-careful-worker-md', use: 'system' },
		[RECHECK]: { layer: 'crew', module: 'my-recheck', use: 'turn' },
		'ratify.md': { layer: 'crew-archetype', module: 'panel-ratify-coord', use: 'turn', role: 'coordinator' },
		'tone.md': { layer: 'crew-archetype', module: 'panel-tone', use: 'system' },
		'legacy/pilot-voice.md': { layer: 'agent', module: 'pilot-voice', use: 'system' },
		'answer.schema.json': { layer: 'base', module: 'kubemoot-base-answer', use: 'schema' }
	});
	const modules = [
		module('kubemoot-base-careful-worker-md', 'base', { file: 'careful-worker.md', use: 'system', order: 10, content: '---\nname: careful\ndescription: "Work carefully"\n---\nSay when you do not know.' }),
		BASE_RECHECK,
		CREW_RECHECK,
		module('kubemoot-base-answer', 'base', { file: 'answer.schema.json', use: 'schema', content: '{"type":"object"}' }),
		module('panel-ratify-coord', 'crew-archetype', { file: 'ratify.md', use: 'turn', content: 'coordinator ratify' }, { 'kubemoot.ai/role': 'coordinator', 'kubemoot.ai/archetype': 'panel' }),
		module('panel-ratify', 'crew-archetype', { file: 'ratify.md', use: 'turn', content: 'general ratify' }, { 'kubemoot.ai/archetype': 'panel' }),
		module('panel-tone', 'crew-archetype', { file: 'tone.md', content: 'Be brief.' }, { 'kubemoot.ai/archetype': 'panel' }),
		module('pilot-voice', 'agent', { content: 'Speak plainly.' }, { 'kubemoot.ai/agent': 'a' }, CREW_NS)
	];
	const data = { [RECHECK]: '[RECHECK] other words', 'ratify.md': 'coordinator ratify', 'answer.schema.json': '{"type":"object"}' };
	const view = buildPromptView(prompt(layersJson, modules, data));

	it('groups the files by layer in merge order, a role beside its layer after the files of no role', () => {
		expect(view.groups.map((g) => `${g.layer}${g.role ? ':' + g.role : ''}`)).toEqual(['base', 'crew-archetype', 'crew-archetype:coordinator', 'crew', 'agent']);
		expect(view.fileCount).toBe(6);
		expect(view.problems).toEqual([]);
	});

	it('orders the files of a layer by the module order, then name', () => {
		expect(view.groups[0].files.map((f) => f.file)).toEqual(['careful-worker.md', 'answer.schema.json']);
	});

	it('shows a system file from its module, without frontmatter, with its description', () => {
		const f = view.groups[0].files[0];
		expect(f).toMatchObject({ use: 'system', text: 'Say when you do not know.', description: 'Work carefully', module: 'kubemoot-base-careful-worker-md', moduleNamespace: OPERATOR });
	});

	it('shows a turn file from the ConfigMap key, and a schema as json', () => {
		const recheck = view.groups[3].files[0];
		expect(recheck).toMatchObject({ file: RECHECK, use: 'turn', text: '[RECHECK] other words', format: 'markdown' });
		expect(view.groups[0].files[1]).toMatchObject({ use: 'schema', format: 'json', text: '{"type":"object"}' });
	});

	it('says which module of which lower layer a file replaced, nearest first', () => {
		expect(view.groups[3].files[0].replaced).toEqual([{ layer: 'base', role: undefined, module: 'kubemoot-base-recheck-md' }]);
		const ratify = view.groups[2].files[0];
		expect(ratify.replaced).toEqual([{ layer: 'crew-archetype', role: undefined, module: 'panel-ratify' }]);
	});

	it('names a file nothing replaced with an empty list, and never reports a legacy module as replacing', () => {
		expect(view.groups[0].files[0].replaced).toEqual([]);
		const legacy = view.groups[4].files[0];
		expect(legacy).toMatchObject({ legacy: true, label: 'pilot-voice.md', text: 'Speak plainly.', replaced: [] });
	});

	it('takes the placeholders and markers from the module frontmatter', () => {
		const recheckBase = buildPromptView(prompt(JSON.stringify({ [RECHECK]: { layer: 'base', module: 'kubemoot-base-recheck-md', use: 'turn' } }), [BASE_RECHECK], { [RECHECK]: 'text' }));
		expect(recheckBase.groups[0].files[0]).toMatchObject({ placeholders: ['asker'], marker: ['[RECHECK]'], description: 'The end of a recheck' });
	});

	it('shows a file whose text cannot be read as having no text', () => {
		const v = buildPromptView(prompt(JSON.stringify({ 'gone.md': { layer: 'base', module: 'missing', use: 'turn' }, 'sys.md': { layer: 'base', module: 'missing2', use: 'system' } }), []));
		expect(v.groups[0].files.map((f) => f.text)).toEqual([null, null]);
	});

	it('reports a malformed layers.json and still builds', () => {
		const v = buildPromptView(prompt('{broken', modules));
		expect(v.groups).toEqual([]);
		expect(v.problems).toEqual(['layers.json is not valid JSON.']);
	});

	it('reports a problem listing the modules, and keeps the files that came from the ConfigMap', () => {
		const p = prompt(JSON.stringify({ [RECHECK]: { layer: 'crew', module: 'my-recheck', use: 'turn' } }), [], { [RECHECK]: 'words' });
		p.modulesProblem = 'The modules could not be listed.';
		const v = buildPromptView(p);
		expect(v.problems).toEqual(['The modules could not be listed.']);
		expect(v.groups[0].files[0]).toMatchObject({ text: 'words', replaced: [] });
	});

	it('has no groups for an agent with no layers.json', () => {
		const v = buildPromptView(prompt(null, []));
		expect(v).toEqual({ groups: [], fileCount: 0, problems: [] });
	});
});

describe('layerNamespace', () => {
	it.each([
		['base', OPERATOR],
		['moot-archetype', OPERATOR],
		['crew-archetype', OPERATOR],
		['moot', CREW_NS],
		['crew', CREW_NS],
		['agent', CREW_NS]
	] as const)('puts the %s layer in %s', (layer, ns) => {
		expect(layerNamespace(layer, CREW_NS, OPERATOR)).toBe(ns);
	});
});

describe('PromptCandidate typing', () => {
	it('is what the route returns', () => {
		const c: PromptCandidate = candidateOf(CREW_RECHECK);
		expect(c.namespace).toBe(CREW_NS);
	});
});

describe('what a person reads at the top of the prompt', () => {
	const sources = JSON.stringify({
		'careful-worker.md': { layer: 'base', module: 'kubemoot-base-careful-worker-md', use: 'system' },
		'answer.schema.json': { layer: 'base', module: 'kubemoot-base-answer', use: 'schema' },
		[RECHECK]: { layer: 'crew', module: 'my-recheck', use: 'turn' },
		'ratify.md': { layer: 'crew-archetype', module: 'panel-ratify-coord', use: 'turn', role: 'coordinator' }
	});
	const modules = [BASE_RECHECK, CREW_RECHECK, module('panel-ratify-coord', 'crew-archetype', { file: 'ratify.md', use: 'turn', content: 'x' }, { 'kubemoot.ai/role': 'coordinator' }), module('kubemoot-base-careful-worker-md', 'base', { file: 'careful-worker.md', use: 'system', content: 'x' }), module('kubemoot-base-answer', 'base', { file: 'answer.schema.json', use: 'schema', content: '{}' })];
	const view = buildPromptView(prompt(sources, modules, { [RECHECK]: 'a', 'ratify.md': 'b', 'answer.schema.json': '{}' }));

	it('puts the agent first and the base last', () => {
		expect(byPrecedence(view.groups).map((g) => g.layer)).toEqual(['crew', 'crew-archetype', 'base']);
		expect(view.groups.map((g) => g.layer)).toEqual(['base', 'crew-archetype', 'crew']);
	});

	it('counts the files by layer in one line, with the replaced ones last', () => {
		expect(promptSummary(view)).toBe('4 files: 2 base, 1 crew archetype (coordinator), 1 crew, 1 replaced');
	});

	it('keeps the capital of Moot in the line', () => {
		const v = buildPromptView(prompt(JSON.stringify({ 'm.md': { layer: 'moot-archetype', module: 'mm', use: 'turn' } }), [module('mm', 'moot-archetype', { file: 'm.md', use: 'turn', content: 'x' })], { 'm.md': 'x' }));
		expect(promptSummary(v)).toBe('1 file: 1 Moot archetype');
	});

	it('says no files, and uses the singular for one file', () => {
		expect(promptSummary({ groups: [], fileCount: 0, problems: [] })).toBe('No files');
		const one = buildPromptView(prompt(JSON.stringify({ [RECHECK]: { layer: 'crew', module: 'my-recheck', use: 'turn' } }), [CREW_RECHECK], { [RECHECK]: 'x' }));
		expect(promptSummary(one)).toMatch(/^1 file: 1 crew/);
	});

	it('keeps the replaced files, or the files whose name has the text, and drops a group left empty', () => {
		expect(filterGroups(view.groups, { replacedOnly: true, name: '' }).map((g) => g.files.map((f) => f.file))).toEqual([[RECHECK]]);
		expect(filterGroups(view.groups, { replacedOnly: false, name: ' SCHEMA ' }).map((g) => g.files.map((f) => f.file))).toEqual([['answer.schema.json']]);
		expect(filterGroups(view.groups, { replacedOnly: true, name: 'ratify' })).toEqual([]);
		expect(filterGroups(view.groups, { replacedOnly: false, name: '' })).toHaveLength(3);
	});

	it('names a layer with its archetype and role', () => {
		expect(layerPhrase('crew-archetype', 'panel', 'coordinator')).toBe('Crew archetype panel, role coordinator');
		expect(layerPhrase('crew')).toBe('Crew');
		expect(layerPhrase('crew-archetype', 'panel')).toBe('Crew archetype panel');
	});
});
