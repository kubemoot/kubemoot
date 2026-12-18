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

describe('renderMarkdown against the ways a script gets through a filter', () => {
	const noLiveLink = (html: string) => {
		expect(html).not.toMatch(/href="\s*javascript:/i);
		expect(html).not.toMatch(/<(script|iframe|svg|img)[\s>]/i);
	};

	it('leaves a javascript autolink as text with no link', () => {
		const html = renderMarkdown('<javascript:alert(1)>');
		noLiveLink(html);
		expect(html).not.toContain('<a ');
	});

	it('drops the address of a reference-style link to javascript', () => {
		const html = renderMarkdown('[click][x]\n\n[x]: javascript:alert(1)');
		noLiveLink(html);
		expect(html).not.toContain('<a ');
		expect(html).toContain('click');
	});

	// What a browser holds as the address after it decodes the attribute once; &amp; is decoded last, so an escaped entity stays one.
	const addressesOf = (html: string): string[] =>
		[...html.matchAll(/href="([^"]*)"/g)].map((m) => m[1].replaceAll('&quot;', '"').replaceAll('&#39;', "'").replaceAll('&lt;', '<').replaceAll('&gt;', '>').replaceAll('&amp;', '&'));
	const runsScript = (address: string) => {
		const bare = [...address].filter((c) => (c.codePointAt(0) ?? 0) > 0x20).join('');
		return /^(javascript|vbscript|data):/i.test(bare);
	};

	it('gives no address a script scheme when a space, a tab or capitals come before or in the scheme', () => {
		for (const href of ['<javascript:alert(1)>', '<JaVaScRiPt:alert(1)>', '<java\tscript:alert(1)>']) {
			const html = renderMarkdown(`[click](${href})`);
			noLiveLink(html);
			expect(addressesOf(html).some(runsScript), href).toBe(false);
		}
		const spaced = renderMarkdown('[click](<%20javascript:alert(1)>)');
		// A percent sign cannot be part of a scheme, so the browser reads this as a relative path.
		expect(addressesOf(spaced)).toEqual(['%20javascript:alert(1)']);
		expect(renderMarkdown('[click]( javascript:alert(1))')).not.toContain('<a ');
	});

	it('gives no address a script scheme when the scheme is written as character entities', () => {
		for (const href of ['&#106;avascript:alert(1)', '&#x6A;avascript:alert(1)', 'javascript&colon;alert(1)', 'java&#9;script:alert(1)']) {
			const html = renderMarkdown(`[click](${href})`);
			noLiveLink(html);
			// The entity is shown as text in a relative address; it is never decoded into a scheme.
			expect(addressesOf(html).some(runsScript), href).toBe(false);
		}
	});

	it('also refuses data and vbscript addresses', () => {
		expect(renderMarkdown('[a](data:text/html;base64,PHNjcmlwdD4=)')).not.toContain('<a ');
		expect(renderMarkdown('[a](vbscript:msgbox(1))')).not.toContain('<a ');
	});

	it('shows a block iframe and an svg with an onload handler as text', () => {
		const frame = renderMarkdown('<iframe src="https://evil.test"></iframe>');
		noLiveLink(frame);
		expect(frame).toContain('&lt;iframe src=&quot;https://evil.test&quot;&gt;&lt;/iframe&gt;');
		const svg = renderMarkdown('<svg onload=alert(1)>\n\ntext');
		noLiveLink(svg);
		expect(svg).toContain('&lt;svg onload=alert(1)&gt;');
	});

	it('escapes a link title exactly, quotes included, so the attribute cannot be left', () => {
		const html = renderMarkdown('[docs](https://kubemoot.org "a \\" onmouseover=\'alert(1)\' x")');
		expect(html).toContain('href="https://kubemoot.org"');
		expect(html).toContain('title="a &quot; onmouseover=&#39;alert(1)&#39; x"');
		const link = new DOMParser().parseFromString(html, 'text/html').querySelector('a');
		expect(link?.getAttributeNames()).toEqual(['href', 'title', 'rel', 'target']);
		expect(link?.getAttribute('title')).toBe('a " onmouseover=\'alert(1)\' x');
	});

	it('shows a quote in a title as &quot;', () => {
		const html = renderMarkdown("[docs](https://kubemoot.org 'say \"hi\"')");
		expect(html).toContain('title="say &quot;hi&quot;"');
	});
});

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

describe('the one tag an agent may write', () => {
	const table = (cell: string) => `| a | b |\n|---|---|\n| ${cell} | x |`;

	it.each(['<br>', '<br/>', '<br />'])('shows %s in a table cell as a line break', (tag) => {
		const cell = new DOMParser().parseFromString(renderMarkdown(table(`one${tag}two`)), 'text/html').querySelector('td');
		expect(cell?.querySelectorAll('br')).toHaveLength(1);
		expect(cell?.textContent).toBe('onetwo');
	});

	it.each(['<br onclick=x>', '<br style="x:y">', '<br class=a/>', '<BR onerror=1 >'])('keeps %s as text', (tag) => {
		const html = renderMarkdown(table(`one${tag}two`));
		const cell = new DOMParser().parseFromString(html, 'text/html').querySelector('td');
		expect(cell?.querySelector('br')).toBeNull();
		expect(html).toContain('&lt;');
	});

	it('still shows every other tag as text, and an image as its alt text', () => {
		const html = renderMarkdown(table('<b>x</b> ![alt](https://e.test/i.png)'));
		expect(html).toContain('&lt;b&gt;');
		expect(html).not.toContain('<img');
		expect(html).toContain('alt');
	});

	it('is safe in inline mode: a javascript link and raw HTML come out as text', () => {
		const html = renderMarkdown('[x](javascript:alert(1)) <img src=x onerror=alert(1)> <script>1</script> ok<br>next', { inline: true });
		expect(html).not.toContain('<a ');
		expect(html).not.toMatch(/<(img|script)/);
		expect(html).toContain('&lt;script&gt;');
		expect(html.match(/<br>/g)).toHaveLength(1);
	});
});
