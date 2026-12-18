// Markdown for reading prompt files. A prompt is text a person wrote for a model, so it can hold anything:
// raw HTML, a script, a link to javascript:. Nothing of that reaches the page: raw HTML is shown as the
// text it is, a link keeps only a safe address, and an image shows its alt text instead of loading.

import { Marked, type Tokens } from 'marked';

const ESCAPES: Record<string, string> = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };

/** The text with the characters that start markup written as entities. */
export function escapeHtml(text: string): string {
	return text.replaceAll(/[&<>"']/g, (c) => ESCAPES[c]);
}

const SCHEME = /^([a-z][a-z0-9+.-]*):/i;
const SAFE_SCHEMES = new Set(['http', 'https', 'mailto']);

function isInvisible(code: number): boolean {
	return code <= 0x20 || (code >= 0x7f && code <= 0x9f);
}

/** Whether an address is one a link may point to: a web or mail address, a fragment, or a relative path. */
export function isSafeHref(href: string): boolean {
	// Control characters and spaces before the scheme are how "java\tscript:" gets past a filter.
	const compact = [...href].filter((c) => !isInvisible(c.codePointAt(0) ?? 0)).join('');
	const scheme = SCHEME.exec(compact);
	return scheme === null || SAFE_SCHEMES.has(scheme[1].toLowerCase());
}

// The one tag an agent may write: a line break, bare, as a table cell has no other way to hold two lines. Any attribute keeps it escaped.
const LINE_BREAK = /^<br( ?\/)?>$/i;

const renderer = {
	html({ text }: Tokens.HTML | Tokens.Tag): string {
		return LINE_BREAK.test(text) ? '<br>' : escapeHtml(text);
	},
	link(this: { parser: { parseInline(tokens: Tokens.Generic[]): string } }, { href, title, tokens }: Tokens.Link): string {
		const text = this.parser.parseInline(tokens);
		if (!isSafeHref(href)) return text;
		const hint = title ? ` title="${escapeHtml(title)}"` : '';
		return `<a href="${escapeHtml(href)}"${hint} rel="noopener noreferrer" target="_blank">${text}</a>`;
	},
	image({ text }: Tokens.Image): string {
		return escapeHtml(text);
	}
};

/** One reader keeps document line breaks (a document), the other turns each line break into <br> (a chat message). */
const reader = new Marked({ gfm: true, breaks: false, renderer });
const chatReader = new Marked({ gfm: true, breaks: true, renderer });

export interface MarkdownOptions {
	/** Each line break of the source is a line break on the page, as in a chat message. */
	breaks?: boolean;
	/** Only the inline marks (emphasis, code, links), with no paragraph around them. */
	inline?: boolean;
}

/** Markdown as HTML that is safe to put on the page: no raw HTML, no script, no unsafe link, no image. */
export function renderMarkdown(source: string, options: MarkdownOptions = {}): string {
	const r = options.breaks ? chatReader : reader;
	return options.inline ? r.parseInline(source, { async: false }) : r.parse(source, { async: false });
}
