import { describe, expect, it } from 'vitest';
import { isAdlText, splitFrontmatter } from './prompt-frontmatter.js';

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

describe('isAdlText', () => {
	it('is true for statements that open with their keywords, one to a line', () => {
		expect(isAdlText('ASSERT a\nNEVER b\nWHEN c THEN d')).toBe(true);
		expect(isAdlText('DEFINE DOMAIN panel-advisory\nDESCRIPTION x\n\nASSERT y\n# a reason line')).toBe(true);
	});

	it('is false for prose and markdown, and for one keyword alone', () => {
		expect(isAdlText('# Title\n\nSome words here.\n\n- one\n- two')).toBe(false);
		expect(isAdlText('ASSERT only one line')).toBe(false);
		expect(isAdlText('')).toBe(false);
		expect(isAdlText('Never say this.\nAlways say that.')).toBe(false);
	});
});
