// The prompt as a model receives it: which files go with every call, which with one kind of turn, which with a
// tool, which with an answer schema. The order of the system files is never worked out here: the operator
// records each file's position in system.txt in layers.json, and the page shows that. A file with no position
// (an older operator), or numbers whose files joined do not make the assembled system.txt, are not numbered.

import { LAYER_LABELS, USES, type PromptFileView, type PromptView } from '#lib/prompt-layers.js';
import type { PromptUse } from '#lib/types/kubemoot.js';

/** Four characters to a token: the one estimate every number on the page comes from. */
export const CHARS_PER_TOKEN = 4;

/** The tokens a text of this many characters is about; an estimate, never a count. */
export function estimateTokens(characters: number): number {
	return Math.ceil(Math.max(0, characters) / CHARS_PER_TOKEN);
}

/** Why every number is an estimate, for the (i) on the top line. */
export const ESTIMATE_NOTE =
	'Estimated at four characters per token, which is rougher for JSON schemas and for text that is not English. The exact count depends on the model Kubemoot picks for each call.';

/** The sizes of a file: its characters (none when its text could not be read) and the estimated tokens. */
const SYSTEM: PromptUse = 'system';
const TURN: PromptUse = 'turn';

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
	/** Why the files carry no numbers, in words; null when they are numbered or the group is not the system prompt. */
	orderNote: string | null;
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

export const ORDER_UNKNOWN = 'Order unknown: this operator does not record positions.';
export const ORDER_UNVERIFIED = 'The order is unverified: the files joined do not make the assembled system prompt.';

/** A text with its runs of whitespace as one space, so a trimmed blank line does not count as a difference. */
const squeezed = (text: string) => text.split(/\s+/).filter(Boolean).join(' ');

/** The system files by the position the operator recorded, or why they cannot be numbered. */
function numberSystem(files: readonly PromptFileView[], assembled: string | null): { ordered: PromptFileView[]; note: string | null } {
	const positions = files.map((f) => f.position);
	if (positions.some((p) => p === undefined)) return { ordered: [...files], note: ORDER_UNKNOWN };
	const ordered = [...files].sort((a, b) => (a.position ?? 0) - (b.position ?? 0));
	const joined = ordered.map((f) => f.text ?? '').join('\n\n');
	if (assembled === null || squeezed(joined) !== squeezed(assembled)) return { ordered: [...files], note: ORDER_UNVERIFIED };
	return { ordered, note: null };
}

function sentGroup(use: PromptUse, view: PromptView, assembled: string | null): SentGroup {
	const all = view.groups.flatMap((g) => g.files).filter((f) => f.use === use);
	const { ordered, note } = use === SYSTEM ? numberSystem(all, assembled) : { ordered: all, note: null };
	const rows: SentFile[] = ordered.map((file) => ({
		file,
		number: use === SYSTEM && note === null ? (file.position ?? null) : null,
		turnKind: use === TURN ? turnKindOf(file) : null,
		tokens: fileTokens(file)
	}));
	const characters = ordered.reduce((n, f) => n + textSize(f), 0);
	return { use, ...TITLES[use], files: rows, orderNote: note, characters, tokens: estimateTokens(characters) };
}

/** The files grouped by when they are sent, in the order a call reads them; a group with no file is left out. */
export function asSent(view: PromptView, assembledSystem: string | null): SentGroup[] {
	return USES.map((use) => sentGroup(use, view, assembledSystem)).filter((g) => g.files.length > 0);
}

const TOTALS_TAIL = 'Tool and schema files attach only to a call that uses them and are not counted.';
const grouped = (n: number) => n.toLocaleString();

/** The sizes of the turn files of the groups, in tokens. */
const turnTokens = (groups: readonly SentGroup[]): number[] => (groups.find((g) => g.use === TURN)?.files ?? []).map((f) => f.tokens);

/** The one line at the top: what a call carries, as a range over the turn files. */
export function sentTotals(groups: readonly SentGroup[]): string {
	const system = groups.find((g) => g.use === SYSTEM)?.tokens ?? 0;
	const turns = turnTokens(groups);
	if (turns.length === 0) return `A call carries about ${grouped(system)} tokens of instructions: the system prompt. ${TOTALS_TAIL}`;
	const [small, large] = [Math.min(...turns), Math.max(...turns)];
	const low = grouped(system + small);
	const range = small === large ? low : `${low} to ${grouped(system + large)}`;
	const plus = small === large ? `${grouped(small)}` : `${grouped(small)} to ${grouped(large)}`;
	return `A call carries about ${range} tokens of instructions: the system prompt (${grouped(system)}) plus one turn file (${plus}). ${TOTALS_TAIL}`;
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
