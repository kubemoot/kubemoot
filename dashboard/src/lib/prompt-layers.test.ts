import { describe, expect, it } from 'vitest';
import type { PromptModule } from '#lib/types/kubemoot.js';
import {
	buildPromptView,
	candidateOf,
	layerMembers,
	layerNamespace,
	moduleUsers,
	promptRefsOf,
	layerOfModule,
	parseLayers,
	splitFrontmatter,
	trimCandidates,
	type LayerSource,
	type PromptCandidate,
	type PromptData
} from './prompt-layers.js';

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

describe('splitFrontmatter', () => {
	it('reads the shown keys and returns the text after the fence', () => {
		const { meta, body } = splitFrontmatter('---\nname: recheck\ndescription: "A line"\nuse: turn\nplaceholders: ["asker", \'who\']\nmarker: ["[X]"]\nother: ignored\n---\n\nText here');
		expect(meta).toEqual({ name: 'recheck', description: 'A line', use: 'turn', placeholders: ['asker', 'who'], marker: ['[X]'] });
		expect(body).toBe('Text here');
	});

	it('treats a file with no frontmatter as all text', () => {
		expect(splitFrontmatter('Just text').body).toBe('Just text');
	});

	it('treats frontmatter that never closes as all text', () => {
		const content = '---\nname: x\nno close';
		expect(splitFrontmatter(content)).toEqual({ meta: { placeholders: [], marker: [] }, body: content });
	});

	it('reads a single unbracketed value as a one-item list and an empty one as none', () => {
		const { meta } = splitFrontmatter('---\nmarker: [X]\nplaceholders:\n---\nbody');
		expect(meta.marker).toEqual(['X']);
		expect(meta.placeholders).toEqual([]);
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

describe('layerMembers', () => {
	const sources = (module: string, layer: LayerSource['layer']): LayerSource[] => [{ file: 'a.md', layer, module, use: 'turn' }];
	const map = new Map<string, LayerSource[]>([
		['pilot/b', sources('m', 'crew')],
		['pilot/a', sources('m', 'crew')],
		['pilot/c', sources('m', 'agent')],
		['pilot/d', sources('other', 'crew')]
	]);

	it('lists the agents whose layers.json names the module in that layer, sorted', () => {
		expect(layerMembers('m', 'crew', map)).toEqual(['pilot/a', 'pilot/b']);
	});

	it('lists none for a module nobody uses', () => {
		expect(layerMembers('unused', 'crew', map)).toEqual([]);
	});
});

describe('PromptCandidate typing', () => {
	it('is what the route returns', () => {
		const c: PromptCandidate = candidateOf(CREW_RECHECK);
		expect(c.namespace).toBe(CREW_NS);
	});
});

describe('moduleUsers', () => {
	const agent = (name: string, spec: unknown = {}, namespace = CREW_NS) => ({ metadata: { name, namespace }, spec });
	const layers = new Map<string, LayerSource[]>([
		[`${CREW_NS}/b`, [{ file: 'a.md', layer: 'crew', module: 'm', use: 'turn' }]],
		[`${CREW_NS}/c`, [{ file: 'a.md', layer: 'base', module: 'm', use: 'turn' }]]
	]);

	it('lists an agent by promptRefs, by layers, or both once with both reasons', () => {
		const users = moduleUsers('m', 'crew', [agent('a', { prompt: { promptRefs: ['m'] } }), agent('b'), agent('d', { promptRefs: ['m'] }), agent('e', { promptRefs: ['x'] })], layers);
		expect(users.map((u) => [u.name, u.via])).toEqual([
			['a', ['promptRefs']],
			['b', ['layers']],
			['d', ['promptRefs']]
		]);
		const both = moduleUsers('m', 'crew', [agent('b', { prompt: { promptRefs: ['m'] } })], layers);
		expect(both[0].via).toEqual(['promptRefs', 'layers']);
	});

	it('counts a layer member only in the layer the module is in', () => {
		expect(moduleUsers('m', 'base', [agent('b'), agent('c')], layers).map((u) => u.name)).toEqual(['c']);
	});

	it('lists nobody for a module nothing uses, and reads an agent with no spec', () => {
		expect(moduleUsers('zzz', 'crew', [agent('a', null)], layers)).toEqual([]);
		expect(promptRefsOf({ metadata: { name: 'x' } })).toEqual([]);
	});
});
