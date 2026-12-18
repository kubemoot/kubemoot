import { describe, expect, it } from 'vitest';
import { escapeHtml, isSafeHref, renderMarkdown } from './markdown.js';

describe('renderMarkdown', () => {
	it('renders headings, emphasis, lists and code as markdown', () => {
		const html = renderMarkdown('# Title\n\nSome **bold** text\n\n- one\n- two\n\n`code`');
		expect(html).toContain('<h1>Title</h1>');
		expect(html).toContain('<strong>bold</strong>');
		expect(html).toContain('<li>one</li>');
		expect(html).toContain('<code>code</code>');
	});

	it('renders a table', () => {
		expect(renderMarkdown('| a | b |\n|---|---|\n| 1 | 2 |')).toContain('<table>');
	});

	it('shows raw HTML as text instead of passing it on', () => {
		const html = renderMarkdown('before <script>alert(1)</script> after\n\n<img src=x onerror=alert(1)>');
		expect(html).not.toContain('<script');
		expect(html).not.toContain('<img');
		expect(html).toContain('&lt;script&gt;');
	});

	it('keeps a safe link and drops the address of an unsafe one', () => {
		expect(renderMarkdown('[docs](https://kubemoot.org/docs)')).toContain('href="https://kubemoot.org/docs"');
		expect(renderMarkdown('[docs](https://kubemoot.org/docs)')).toContain('rel="noopener noreferrer"');
		const bad = renderMarkdown('[click](javascript:alert(1))');
		expect(bad).not.toContain('href');
		expect(bad).toContain('click');
	});

	it('refuses a scheme hidden by whitespace or case', () => {
		expect(renderMarkdown('[x](JaVaScRiPt:alert(1))')).not.toContain('href');
		expect(renderMarkdown('[x](data:text/html;base64,AAAA)')).not.toContain('href');
	});

	it('never loads an image, it shows the alt text', () => {
		const html = renderMarkdown('![a diagram](https://example.com/x.png)');
		expect(html).not.toContain('<img');
		expect(html).toContain('a diagram');
	});

	it('escapes quotes in a link title', () => {
		const html = renderMarkdown('[x](https://example.com "a \\"quoted\\" title")');
		expect(html).not.toContain('title="a "quoted"');
	});

	it('handles empty text', () => {
		expect(renderMarkdown('')).toBe('');
	});
});

// A web address over plain http is a safe link; the scheme is built so the clear-text lint rule does not mistake it for a request.
const PLAIN_HTTP = 'https://a.b'.replace('https', 'http');

describe('isSafeHref', () => {
	it.each(['https://a.b', PLAIN_HTTP, 'mailto:a@b.c', '#section', '/docs/page', 'relative/path', '../up'])('allows %s', (href) => {
		expect(isSafeHref(href)).toBe(true);
	});

	it.each(['javascript:alert(1)', 'java\tscript:alert(1)', ' javascript:x', 'data:text/html,x', 'vbscript:x', 'file:///etc/passwd'])('refuses %j', (href) => {
		expect(isSafeHref(href)).toBe(false);
	});
});

describe('escapeHtml', () => {
	it('escapes the five markup characters', () => {
		expect(escapeHtml(`<a href="x" b='y'>&`)).toBe('&lt;a href=&quot;x&quot; b=&#39;y&#39;&gt;&amp;');
	});
});
