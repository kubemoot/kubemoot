// The frontmatter of a prompt file: the few keys the dashboard shows, and the text after them.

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

const ADL_OPENERS = ['DEFINE', 'DESCRIPTION', 'ASSERT', 'NEVER', 'ALWAYS', 'WHEN', 'ON', 'IF', 'ENFORCE', 'ROLE', 'PURPOSE'];

/**
 * Whether a prompt text is ADL: statements one to a line, each opening with its keyword. Markdown would run
 * those lines together into one paragraph, so ADL is shown as the lines it is. A text is ADL when most of its
 * non-empty lines open with a keyword.
 */
export function isAdlText(text: string): boolean {
	const lines = text.split('\n').filter((l) => l.trim() !== '' && !l.trimStart().startsWith('#'));
	if (lines.length === 0) return false;
	const opens = lines.filter((l) => ADL_OPENERS.some((k) => l.startsWith(`${k} `) || l === k)).length;
	return opens * 2 >= lines.length && opens >= 2;
}
