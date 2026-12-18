// An agent's prompt as the files it is made of. The operator merges the PromptModules of six layers into
// the agent's `<agent>-policy` ConfigMap and records, in layers.json, which layer and module each file came
// from. This module reads that record back, groups the files by layer in merge order, and says which file of
// a lower layer each one replaced. It holds no I/O: the prompt route and the pages hand it what they read.

import type { PromptModule, PromptUse } from '#lib/types/kubemoot.js';

/** The layers, most general first: a later layer replaces a file of an earlier one. */
export const LAYERS = ['base', 'moot-archetype', 'moot', 'crew-archetype', 'crew', 'agent'] as const;
export type Layer = (typeof LAYERS)[number];

export const LAYER_LABELS: Record<Layer, string> = {
	base: 'Base',
	'moot-archetype': 'Moot archetype',
	moot: 'Moot',
	'crew-archetype': 'Crew archetype',
	crew: 'Crew',
	agent: 'Agent'
};

/** Who owns each layer, for the heading's help. */
export const LAYER_OWNERS: Record<Layer, string> = {
	base: 'Kubemoot ships these for every agent of the cluster.',
	'moot-archetype': "The MootArchetype's author wrote these for every agent of a Moot on that archetype.",
	moot: "The Moot's designer wrote these for every agent of the Moot.",
	'crew-archetype': "The CrewArchetype's author wrote these for the agents of crews on that archetype; a file for one role reaches only agents of that role.",
	crew: "The crew's designer listed these in spec.promptRefs.",
	agent: "The agent's designer wrote these for this one agent."
};

export const USES: readonly PromptUse[] = ['system', 'turn', 'tool', 'schema'];

/** What each use means, for the badge's help. */
export const USE_MEANINGS: Record<PromptUse, string> = {
	system: 'Joins the system prompt the agent starts with.',
	turn: 'The words of one turn that the runtime builds.',
	tool: 'Words about a tool or its results.',
	schema: 'A JSON Schema for an answer.'
};

/** The key of a module with no spec.file: a system file named for the module. */
export const LEGACY_PREFIX = 'legacy/';

/** The ConfigMap keys that are not prompt files. */
export const SYSTEM_KEY = 'system.txt';
export const LAYERS_KEY = 'layers.json';

/** One entry of layers.json: where a file of the effective prompt came from. */
export interface LayerSource {
	/** The file name (the key of layers.json). */
	file: string;
	layer: Layer;
	module: string;
	use: PromptUse;
	/** The discussion role a crew-archetype file is for; none for a file every role takes. */
	role?: string;
}

/** layers.json read back: its entries in file-name order, and what was wrong with it, if anything. */
export interface ParsedLayers {
	sources: LayerSource[];
	problem: string | null;
}

function isLayer(value: unknown): value is Layer {
	return typeof value === 'string' && (LAYERS as readonly string[]).includes(value);
}

function isUse(value: unknown): value is PromptUse {
	return typeof value === 'string' && (USES as readonly string[]).includes(value);
}

function sourceOf(file: string, raw: unknown): LayerSource | null {
	if (typeof raw !== 'object' || raw === null) return null;
	const { layer, module, use, role } = raw as Record<string, unknown>;
	if (!isLayer(layer) || typeof module !== 'string' || module === '') return null;
	const source: LayerSource = { file, layer, module, use: isUse(use) ? use : 'system' };
	if (typeof role === 'string' && role !== '') source.role = role;
	return source;
}

function skippedNote(skipped: number): string | null {
	if (skipped === 0) return null;
	const noun = skipped === 1 ? 'entry' : 'entries';
	const verb = skipped === 1 ? 'is' : 'are';
	return `${skipped} ${noun} of layers.json could not be read and ${verb} left out.`;
}

/** The JSON of layers.json when it is an object, else the reason it is not. */
function layersObject(raw: string): { value: Record<string, unknown> } | { problem: string } {
	let value: unknown;
	try {
		value = JSON.parse(raw);
	} catch {
		return { problem: 'layers.json is not valid JSON.' };
	}
	if (typeof value !== 'object' || value === null || Array.isArray(value)) return { problem: 'layers.json is not an object of file names.' };
	return { value: value as Record<string, unknown> };
}

/**
 * layers.json as the operator wrote it: an object of file name to {layer, module, use, role}. Anything
 * else is reported in `problem` and read as far as it can be: an entry that is not an object, or names no
 * known layer, is skipped, and the rest still show.
 */
export function parseLayers(raw: string | null | undefined): ParsedLayers {
	if (raw === null || raw === undefined || raw.trim() === '') return { sources: [], problem: null };
	const parsed = layersObject(raw);
	if ('problem' in parsed) return { sources: [], problem: parsed.problem };
	const sources = Object.entries(parsed.value)
		.map(([file, entry]) => sourceOf(file, entry))
		.filter((s): s is LayerSource => s !== null)
		.sort((a, b) => a.file.localeCompare(b.file));
	return { sources, problem: skippedNote(Object.keys(parsed.value).length - sources.length) };
}

/** The label that names a module's layer; a module with none is a crew module. */
export const LAYER_LABEL_KEY = 'kubemoot.ai/layer';
const ROLE_LABEL_KEY = 'kubemoot.ai/role';
const ARCHETYPE_LABEL_KEY = 'kubemoot.ai/archetype';
const AGENT_LABEL_KEY = 'kubemoot.ai/agent';

/** What the page knows of a PromptModule: where it lives, what file it provides, its text when it is needed. */
export interface PromptCandidate {
	module: string;
	namespace: string;
	/** The file it provides: spec.file, else legacy/<module>.md. */
	file: string;
	layer: Layer;
	role?: string;
	archetype?: string;
	agent?: string;
	use: PromptUse;
	order: number;
	/** The module's text as written, with its frontmatter. Left out of the modules that are not shown. */
	content?: string;
}

/** The use a module declares: only a module with a file has one; a legacy module is always system. */
function useOf(m: PromptModule): PromptUse {
	const use = m.spec?.use;
	return m.spec?.file && isUse(use) ? use : 'system';
}

/** The layer a module's label names; a module with none, or an unknown one, is a crew module. */
function layerOf(labels: Record<string, string>): Layer {
	const labelled = labels[LAYER_LABEL_KEY];
	return isLayer(labelled) ? labelled : 'crew';
}

/** The role, archetype and agent a module's labels name; each is left out when unset. */
function labelled(labels: Record<string, string>): Pick<PromptCandidate, 'role' | 'archetype' | 'agent'> {
	return {
		role: labels[ROLE_LABEL_KEY] || undefined,
		archetype: labels[ARCHETYPE_LABEL_KEY] || undefined,
		agent: labels[AGENT_LABEL_KEY] || undefined
	};
}

/** A PromptModule as a candidate. */
export function candidateOf(m: PromptModule): PromptCandidate {
	const labels = m.metadata.labels ?? {};
	return {
		module: m.metadata.name,
		namespace: m.metadata.namespace ?? '',
		file: m.spec?.file || `${LEGACY_PREFIX}${m.metadata.name}.md`,
		layer: layerOf(labels),
		...labelled(labels),
		use: useOf(m),
		order: m.spec?.order ?? 100,
		content: m.spec?.content
	};
}

/**
 * The candidates of a module list, each with its text only when layers.json names it (module and layer):
 * the text of the others is not needed to show the prompt, and the base layer alone is dozens of files.
 */
export function trimCandidates(modules: readonly PromptModule[], sources: readonly LayerSource[]): PromptCandidate[] {
	const shown = new Set(sources.map((s) => `${s.layer}/${s.module}`));
	return modules.map((m) => {
		const c = candidateOf(m);
		if (!shown.has(`${c.layer}/${c.module}`)) delete c.content;
		return c;
	});
}

/** The frontmatter keys a prompt file declares that the page shows. */
export interface FileMeta {
	name?: string;
	description?: string;
	use?: string;
	placeholders: string[];
	marker: string[];
}

const FENCE = '---';

function unquote(value: string): string {
	const t = value.trim();
	const quoted = t.length >= 2 && ((t.startsWith('"') && t.endsWith('"')) || (t.startsWith("'") && t.endsWith("'")));
	return quoted ? t.slice(1, -1) : t;
}

function listOf(value: string): string[] {
	const t = value.trim();
	if (!t.startsWith('[') || !t.endsWith(']')) return t === '' ? [] : [unquote(t)];
	return t
		.slice(1, -1)
		.split(',')
		.map(unquote)
		.filter((item) => item !== '');
}

function applyMeta(meta: FileMeta, key: string, value: string): void {
	if (key === 'name' || key === 'description' || key === 'use') meta[key] = unquote(value);
	else if (key === 'placeholders' || key === 'marker') meta[key] = listOf(value);
}

/**
 * A prompt file's frontmatter and its text. A file with no frontmatter, or whose frontmatter opens and
 * never closes, is all text. Only the keys the page shows are read; the operator does the real parsing.
 */
export function splitFrontmatter(content: string): { meta: FileMeta; body: string } {
	const meta: FileMeta = { placeholders: [], marker: [] };
	const lines = content.split('\n');
	if (lines[0]?.trim() !== FENCE) return { meta, body: content };
	const close = lines.findIndex((line, i) => i > 0 && line.trim() === FENCE);
	if (close < 0) return { meta, body: content };
	for (const line of lines.slice(1, close)) {
		const colon = line.indexOf(':');
		if (colon > 0) applyMeta(meta, line.slice(0, colon).trim(), line.slice(colon + 1));
	}
	return { meta, body: lines.slice(close + 1).join('\n').replace(/^\n+/, '') };
}

/** How a file's text is shown: markdown rendered, JSON as code. */
export type TextFormat = 'markdown' | 'json';

/** A module a file replaced, found in a lower layer. */
export interface Replaced {
	layer: Layer;
	role?: string;
	module: string;
}

/** One file of the effective prompt, ready to show. */
export interface PromptFileView {
	/** The key in layers.json, as the operator wrote it. */
	file: string;
	/** What to call it: the file name, or for a legacy module the module's name. */
	label: string;
	legacy: boolean;
	layer: Layer;
	role?: string;
	use: PromptUse;
	module: string;
	moduleNamespace: string | null;
	description?: string;
	placeholders: string[];
	marker: string[];
	/** The file's text without frontmatter; null when it could not be read. */
	text: string | null;
	format: TextFormat;
	/** The files of lower layers this one replaced, nearest first. */
	replaced: Replaced[];
}

/** The files of one layer (and, in the crew-archetype layer, of one role). */
export interface PromptGroup {
	layer: Layer;
	role?: string;
	files: PromptFileView[];
}

/** Everything the agent page shows of the prompt. */
export interface PromptView {
	groups: PromptGroup[];
	fileCount: number;
	/** What could not be read, in words for a person. */
	problems: string[];
}

/** What the prompt route returns, and what the page hands to buildPromptView. */
export interface PromptData {
	configMapName: string;
	/** The agent's namespace. */
	namespace: string;
	/** The operator's namespace, where the base and archetype modules live. */
	operatorNamespace: string;
	systemPrompt: string | null;
	keys: string[];
	data: Record<string, string>;
	/** layers.json, parsed; null when the ConfigMap has none. */
	layers: ParsedLayers | null;
	/** The PromptModules of the agent's namespace and the operator's, with text only for those layers.json names. */
	modules: PromptCandidate[];
	/** The modules could not be listed (not permitted, or not found); the files still show from the ConfigMap. */
	modulesProblem?: string | null;
}

/** The rank of a file in the merge: its layer, then a role file above a file that names no role. */
function rank(layer: Layer, role: string | undefined): number {
	return LAYERS.indexOf(layer) * 2 + (role ? 1 : 0);
}

/** Where a layer's modules live: the operator's namespace for the base and archetype layers, the agent's for the rest. */
export function layerNamespace(layer: Layer, agentNamespace: string, operatorNamespace: string): string {
	return layer === 'base' || layer === 'moot-archetype' || layer === 'crew-archetype' ? operatorNamespace : agentNamespace;
}

function findCandidate(source: LayerSource, candidates: readonly PromptCandidate[]): PromptCandidate | undefined {
	return candidates.find((c) => c.module === source.module && c.layer === source.layer && c.file === source.file);
}

function textOf(source: LayerSource, candidate: PromptCandidate | undefined, data: Record<string, string>): { text: string | null; meta: FileMeta | null } {
	if (source.use !== 'system') {
		const written = data[source.file];
		// The operator wrote the body without its frontmatter; the module still has the description.
		const meta = candidate?.content === undefined ? null : splitFrontmatter(candidate.content).meta;
		return { text: written ?? null, meta };
	}
	if (candidate?.content === undefined) return { text: null, meta: null };
	const { meta, body } = splitFrontmatter(candidate.content);
	return { text: body, meta };
}

function replacedBy(source: LayerSource, candidates: readonly PromptCandidate[]): Replaced[] {
	if (source.file.startsWith(LEGACY_PREFIX)) return [];
	const mine = rank(source.layer, source.role);
	return candidates
		.filter((c) => c.file === source.file && rank(c.layer, c.role) < mine)
		.sort((a, b) => rank(b.layer, b.role) - rank(a.layer, a.role))
		.map((c) => ({ layer: c.layer, role: c.role, module: c.module }));
}

function viewOf(source: LayerSource, candidates: readonly PromptCandidate[], data: Record<string, string>, agentNamespace: string, operatorNamespace: string): PromptFileView {
	const candidate = findCandidate(source, candidates);
	const { text, meta } = textOf(source, candidate, data);
	const legacy = source.file.startsWith(LEGACY_PREFIX);
	return {
		file: source.file,
		label: legacy ? `${source.module}.md` : source.file,
		legacy,
		layer: source.layer,
		role: source.role,
		use: source.use,
		module: source.module,
		moduleNamespace: candidate?.namespace ?? layerNamespace(source.layer, agentNamespace, operatorNamespace),
		description: meta?.description,
		placeholders: meta?.placeholders ?? [],
		marker: meta?.marker ?? [],
		text,
		format: source.file.endsWith('.json') ? 'json' : 'markdown',
		replaced: replacedBy(source, candidates)
	};
}

function compareFiles(a: PromptFileView, b: PromptFileView, orders: Map<string, number>): number {
	const order = (f: PromptFileView) => orders.get(`${f.layer}/${f.module}`) ?? 100;
	return order(a) - order(b) || a.module.localeCompare(b.module) || a.file.localeCompare(b.file);
}

/** The prompt grouped by layer in merge order; in the crew-archetype layer the files of no role come before each role's. */
export function buildPromptView(prompt: PromptData): PromptView {
	const agentNamespace = prompt.namespace;
	const operatorNamespace = prompt.operatorNamespace;
	const problems: string[] = [];
	const parsed = prompt.layers ?? { sources: [], problem: null };
	if (parsed.problem) problems.push(parsed.problem);
	if (prompt.modulesProblem) problems.push(prompt.modulesProblem);
	// A response from an older route has neither; the files then show from the ConfigMap alone.
	const modules = prompt.modules ?? [];
	const data = prompt.data ?? {};
	const orders = new Map(modules.map((m) => [`${m.layer}/${m.module}`, m.order]));
	const files = parsed.sources.map((s) => viewOf(s, modules, data, agentNamespace, operatorNamespace));
	const groups = new Map<string, PromptGroup>();
	for (const f of files) {
		const key = `${f.layer}/${f.role ?? ''}`;
		const group = groups.get(key) ?? { layer: f.layer, role: f.role, files: [] };
		group.files.push(f);
		groups.set(key, group);
	}
	const ordered = [...groups.values()].sort((a, b) => rank(a.layer, a.role) - rank(b.layer, b.role) || (a.role ?? '').localeCompare(b.role ?? ''));
	for (const g of ordered) g.files.sort((a, b) => compareFiles(a, b, orders));
	return { groups: ordered, fileCount: files.length, problems };
}

/** The agents (by the key the map uses) whose layers.json names the module in the layer, for a PromptModule's "Referenced by". */
export function layerMembers(moduleName: string, layer: Layer, layers: ReadonlyMap<string, readonly LayerSource[]>): string[] {
	return [...layers]
		.filter(([, sources]) => sources.some((s) => s.module === moduleName && s.layer === layer))
		.map(([agent]) => agent)
		.sort((a, b) => a.localeCompare(b));
}

/** The layer a PromptModule is in: its label, else the crew layer. */
export function layerOfModule(m: PromptModule): Layer {
	return candidateOf(m).layer;
}

/** An agent that uses a module, and how: it lists it in spec.promptRefs, its layers.json names it, or both. */
export interface ModuleUser {
	/** namespace/name */
	key: string;
	name: string;
	namespace: string;
	via: ('promptRefs' | 'layers')[];
}

interface AgentLike {
	metadata: { name: string; namespace?: string };
	spec?: unknown;
}

/** The names an agent lists in spec.promptRefs (the field's two places in the CRD's history). */
export function promptRefsOf(agent: AgentLike): string[] {
	const spec = (agent.spec ?? {}) as { prompt?: { promptRefs?: string[] }; promptRefs?: string[] };
	return spec.prompt?.promptRefs ?? spec.promptRefs ?? [];
}

/**
 * The agents that use a PromptModule: those whose spec.promptRefs lists it, and those whose layers.json
 * (by key namespace/name) names it in its layer. An agent that does both is listed once, with both reasons.
 */
export function moduleUsers(
	moduleName: string,
	layer: Layer,
	agents: readonly AgentLike[],
	layers: ReadonlyMap<string, readonly LayerSource[]>
): ModuleUser[] {
	const inLayers = new Set(layerMembers(moduleName, layer, layers));
	const users: ModuleUser[] = [];
	for (const agent of agents) {
		const namespace = agent.metadata.namespace ?? '';
		const key = `${namespace}/${agent.metadata.name}`;
		const via: ModuleUser['via'] = [];
		if (promptRefsOf(agent).includes(moduleName)) via.push('promptRefs');
		if (inLayers.has(key)) via.push('layers');
		if (via.length > 0) users.push({ key, name: agent.metadata.name, namespace, via });
	}
	return users.sort((a, b) => a.key.localeCompare(b.key));
}
