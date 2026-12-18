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

const reader = new Marked({
	gfm: true,
	breaks: false,
	renderer: {
		html({ text }: Tokens.HTML | Tokens.Tag): string {
			return escapeHtml(text);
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
	}
});

/** Markdown as HTML that is safe to put on the page: no raw HTML, no script, no unsafe link, no image. */
export function renderMarkdown(source: string): string {
	return reader.parse(source, { async: false });
}
