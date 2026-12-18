import { render } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import Markdown from './Markdown.svelte';

const HOSTILE = 'before <script>alert(1)</script> <img src=x onerror=alert(1)> [x](javascript:alert(1)) after';

describe('Markdown', () => {
	it('draws agent text with a script tag as text, with no element made from it', () => {
		const { container } = render(Markdown, { source: HOSTILE });
		expect(container.querySelector('script, img')).toBeNull();
		expect(container.querySelector('a')).toBeNull();
		expect(container.textContent).toContain('<script>alert(1)</script>');
	});

	it('keeps a line break as a break only when asked, as chat text does', () => {
		expect(render(Markdown, { source: 'one\ntwo' }).container.querySelector('br')).toBeNull();
		expect(render(Markdown, { source: 'one\ntwo', breaks: true }).container.querySelector('br')).not.toBeNull();
	});

	it('draws inline marks with no paragraph around them', () => {
		const { container } = render(Markdown, { source: 'a **bold** `code`', inline: true });
		expect(container.querySelector('p')).toBeNull();
		expect(container.querySelector('strong')?.textContent).toBe('bold');
	});

	it('draws no wrapper in bare mode, so the page element around it styles the HTML', () => {
		const { container } = render(Markdown, { source: 'text', bare: true });
		expect(container.querySelector('.markdown')).toBeNull();
		expect(container.querySelector('p')?.textContent).toBe('text');
	});
});
