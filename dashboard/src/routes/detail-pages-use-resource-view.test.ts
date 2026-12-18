import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

// A detail page offers the YAML and JSON of its object through ResourceView, directly or through DetailPanel
// (given `resource`) or KindDetailPage. A new kind cannot ship a detail page without it.
const routesDir = join(process.cwd(), 'src/routes');
const DETAIL = '[name]';
const detailPages = readdirSync(routesDir, { withFileTypes: true })
	.filter((d) => d.isDirectory() && d.name !== 'api')
	.map((d) => ({ dir: d.name, file: join(routesDir, d.name, DETAIL, '+page.svelte') }))
	.filter((p) => {
		try {
			readFileSync(p.file);
			return true;
		} catch {
			return false;
		}
	});

const rendersResourceView = (source: string) =>
	/<ResourceView[\s>]/.test(source) || /<DetailPanel\b[^>]*\sresource=\{/.test(source) || /<KindDetailPage\b/.test(source);

describe('every detail page renders ResourceView', () => {
	it('finds the detail pages', () => {
		expect(detailPages.length).toBeGreaterThan(20);
	});

	it.each(detailPages)('$dir', ({ file }) => {
		expect(rendersResourceView(readFileSync(file, 'utf8'))).toBe(true);
	});
});
