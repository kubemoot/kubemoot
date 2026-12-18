// The prompt as a model receives it: which files go with every call, which with one kind of turn, which with a
// tool, which with an answer schema, and the order the system files are joined in. The order mirrors the
// operator's joinSystem (operator/internal/promptlayers/merge.go): the layer, a role file after a file of no
// role, then spec.order, then the module name, then the file name. buildPromptView already sorts a layer's
// files that way, so the system files in view order are the files in system.txt order.

import { LAYER_LABELS, USES, type PromptFileView, type PromptView } from '#lib/prompt-layers.js';
import type { PromptUse } from '#lib/types/kubemoot.js';

/** Four characters to a token: the one estimate every number on the page comes from. */
export const CHARS_PER_TOKEN = 4;

/** The tokens a text of this many characters is about; an estimate, never a count. */
export function estimateTokens(characters: number): number {
	return Math.ceil(Math.max(0, characters) / CHARS_PER_TOKEN);
}

/** Why every number is an estimate, for the (i) on the top line. */
export const ESTIMATE_NOTE = 'Estimated at four characters per token. The exact count depends on the model Kubemoot picks for each call.';

/** The sizes of a file: its characters (none when its text could not be read) and the estimated tokens. */
const textSize = (file: PromptFileView) => file.text?.length ?? 0;
export const fileTokens = (file: PromptFileView): number => estimateTokens(textSize(file));

/** A file in a group of the "As sent" view. */
export interface SentFile {
	file: PromptFileView;
	/** The place in the system prompt, from 1; only for a system file. */
	number: number | null;
	/** What kind of turn uses the file, from its name; only for a turn file. */
	turnKind: string | null;
	tokens: number;
}

/** When the files of a group are sent. */
export interface SentGroup {
	use: PromptUse;
	title: string;
	/** Said plainly under the title; empty for the system prompt. */
	note: string;
	files: SentFile[];
	characters: number;
	tokens: number;
}

const TITLES: Record<PromptUse, { title: string; note: string }> = {
	system: { title: 'Every call: the system prompt', note: '' },
	turn: { title: 'One per turn: the runtime uses the file for the kind of turn it builds', note: 'These files are not part of the system prompt.' },
	tool: { title: 'With a tool', note: 'These files are not part of the system prompt; they go with a call that uses a tool.' },
	schema: { title: 'With an answer (schema)', note: 'These files are not part of the system prompt; they go with a call that must answer in a shape.' }
};

/** The turn a file is for, from its name without its extension ("recheck.md" is "recheck"); null when the name gives none. */
export function turnKindOf(file: PromptFileView): string | null {
	const dot = file.label.lastIndexOf('.');
	const stem = dot > 0 ? file.label.slice(0, dot) : file.label;
	return stem === '' || file.legacy ? null : stem;
}

/** The system files in the order the operator joins them into system.txt. */
export function systemOrder(view: PromptView): PromptFileView[] {
	return view.groups.flatMap((g) => g.files).filter((f) => f.use === 'system');
}

function sentGroup(use: PromptUse, view: PromptView): SentGroup {
	const files = view.groups.flatMap((g) => g.files).filter((f) => f.use === use);
	const rows: SentFile[] = files.map((file, i) => ({
		file,
		number: use === 'system' ? i + 1 : null,
		turnKind: use === 'turn' ? turnKindOf(file) : null,
		tokens: fileTokens(file)
	}));
	const characters = files.reduce((n, f) => n + textSize(f), 0);
	return { use, ...TITLES[use], files: rows, characters, tokens: estimateTokens(characters) };
}

/** The files grouped by when they are sent, in the order a call reads them; a group with no file is left out. */
export function asSent(view: PromptView): SentGroup[] {
	return USES.map((use) => sentGroup(use, view)).filter((g) => g.files.length > 0);
}

/** The one line at the top: what a call carries, as a range over the turn files. */
export function sentTotals(groups: readonly SentGroup[]): string {
	const system = groups.find((g) => g.use === 'system')?.tokens ?? 0;
	const turns = (groups.find((g) => g.use === 'turn')?.files ?? []).map((f) => f.tokens);
	const tail = 'Tool and schema files attach only to a call that uses them and are not counted.';
	if (turns.length === 0) return `A call carries about ${system.toLocaleString()} tokens of instructions: the system prompt. ${tail}`;
	const low = system + Math.min(...turns);
	const high = system + Math.max(...turns);
	const range = low === high ? `${low.toLocaleString()}` : `${low.toLocaleString()} to ${high.toLocaleString()}`;
	return `A call carries about ${range} tokens of instructions: the system prompt (${system.toLocaleString()}) plus one turn file (${Math.min(...turns).toLocaleString()} to ${Math.max(...turns).toLocaleString()}). ${tail}`;
}

/** Words for a file's size: "about 120 tokens". */
export function tokensLabel(tokens: number): string {
	return `about ${tokens.toLocaleString()} tokens`;
}

/** What the "Use" filter offers. */
export type UseFilter = PromptUse | 'all';
export const USE_FILTERS: readonly UseFilter[] = ['all', ...USES];

/** The "As sent" groups with only the files the filters keep (numbers stay); a group with none is left out. */
export function filterSent(groups: readonly SentGroup[], keeps: (file: PromptFileView) => boolean): SentGroup[] {
	return groups.map((g) => ({ ...g, files: g.files.filter((f) => keeps(f.file)) })).filter((g) => g.files.length > 0);
}

/** A file's layer as a row shows it: "Crew archetype, role coordinator". */
export const layerOfFile = (file: PromptFileView): string => (file.role ? `${LAYER_LABELS[file.layer]}, role ${file.role}` : LAYER_LABELS[file.layer]);
