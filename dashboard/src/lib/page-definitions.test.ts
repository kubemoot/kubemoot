import { readdirSync, readFileSync } from 'node:fs';
import { join, relative, sep } from 'node:path';
import { describe, expect, it } from 'vitest';
import { PAGE_DEFINITIONS, listsObjects, menuLabel, pageDefinition, scopeOfRoute, type PageRoute } from './page-definitions.js';

const routesDir = join(process.cwd(), 'src', 'routes');

function pageFiles(dir: string): string[] {
	return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
		const path = join(dir, entry.name);
		if (entry.isDirectory()) return pageFiles(path);
		return entry.name === '+page.svelte' ? [path] : [];
	});
}

function routeId(file: string): string {
	const dir = relative(routesDir, file).split(sep).slice(0, -1).join('/');
	return '/' + dir;
}

const pages = pageFiles(routesDir).map((file) => ({ file, route: routeId(file), source: readFileSync(file, 'utf8') }));
const escapeRegExp = (text: string) => text.replaceAll(/[.*+?^${}()|[\]\\]/g, String.raw`\$&`);
const sentences = (text: string) => text.split(/(?<=\.)\s+/).filter(Boolean);

describe('page definitions', () => {
	it('finds the pages', () => {
		expect(pages.length).toBeGreaterThan(30);
	});

	it.each(pages)('$route has a definition', ({ route }) => {
		expect(Object.keys(PAGE_DEFINITIONS)).toContain(route);
	});

	it.each(pages)('$route renders the page title component', ({ route, source }) => {
		const used = new RegExp(String.raw`<(PageTitle|ResourceList|DetailPanel|ListDetailLayout|KindListPage|KindDetailPage)[^>]*\sroute="${escapeRegExp(route)}"`);
		expect(source).toMatch(used);
	});

	it('has no definition for a route that does not exist', () => {
		const routes = new Set(pages.map((p) => p.route));
		for (const key of Object.keys(PAGE_DEFINITIONS)) expect(routes.has(key)).toBe(true);
	});

	it.each(Object.entries(PAGE_DEFINITIONS))('%s has a term and a purpose of short plain sentences', (_route, def) => {
		for (const text of [def.term, def.purpose]) {
			expect(sentences(text).length).toBeGreaterThanOrEqual(1);
			for (const sentence of sentences(text)) expect(sentence.split(/\s+/).length).toBeLessThanOrEqual(20);
		}
		const all = `${def.title} ${def.term} ${def.purpose}`;
		expect(all).toMatch(/^[\x20-\x7e]+$/);
		expect(all).not.toMatch(/\bGPUs?\b|consultation/i);
	});

	it.each(pages)('$route does not override the defined title unless it is a resource name', ({ route, source }) => {
		if (route.includes('[')) return;
		expect(source).not.toMatch(/<(PageTitle|ResourceList)[^>]*route="[^"]*"\s+title="/);
	});

	it('uses the menu label when one is set, else the title', () => {
		expect(menuLabel('/nodes')).toBe('Nodes');
		expect(pageDefinition('/nodes').title).toBe('Kubernetes Nodes');
		expect(menuLabel('/agents')).toBe('Agents');
	});

	describe('singular and plural words', () => {
		const IRREGULAR: Record<string, string> = { Access: 'Accesses', Policy: 'Policies' };
		const plural = (word: string) => IRREGULAR[word] ?? `${word}s`;
		const pluralTitle = (singular: string) => {
			const words = singular.split(' ');
			const last = words.pop() ?? '';
			return [...words, plural(last)].join(' ');
		};
		const detailOf = (route: string) => `${route}/[name]` as PageRoute;
		const pairs = (Object.keys(PAGE_DEFINITIONS) as PageRoute[])
			.filter((route) => detailOf(route) in PAGE_DEFINITIONS)
			.map((route) => ({ route, list: pageDefinition(route), detail: pageDefinition(detailOf(route)) }));

		it('finds the list and detail pairs', () => {
			expect(pairs.length).toBeGreaterThan(20);
		});

		it.each(pairs)('$route title is the plural of its detail page title', ({ list, detail }) => {
			expect(list.title).toBe(pluralTitle(detail.title));
		});

		it.each(pairs)('$route menu label is plural', ({ route, detail }) => {
			const lastWord = (text: string) => text.split(' ').at(-1)?.toLowerCase();
			expect(lastWord(menuLabel(route))).not.toBe(lastWord(detail.title));
		});
	});

	describe('scope: who owns what a page shows', () => {
		const SCOPES = ['crew', 'moot', 'namespace', 'none'];
		const SCOPE_OF: Record<string, string[]> = {
			crew: ['/', '/conversations', '/discussions', '/crews', '/agents', '/recruitments', '/fitness', '/crewfitnesses', '/crewfitnesssuites', '/crew-memory', '/promptmodules', '/skills', '/crewschedulingpolicies', '/topology'],
			moot: ['/ragsources', '/mcpservers', '/notificationsinks', '/busaccesses'],
			namespace: ['/models', '/modelservers', '/embeddingmodels', '/rerankmodels', '/mcpgateways', '/mcpcatalogs', '/mcpqualitypolicies', '/mcpreports'],
			none: ['/moot', '/crewarchetypes', '/mootarchetypes', '/nodes', '/config', '/operator', '/nats', '/signin']
		};

		it.each(pages)('$route has exactly one scope', ({ route }) => {
			const scope = PAGE_DEFINITIONS[route as PageRoute].scope;
			expect(SCOPES).toContain(scope);
		});

		it('is the one scope of each page in the table, and the table names every list page', () => {
			const listRoutes = pages.map((p) => p.route).filter((r) => !r.includes('['));
			const named = Object.values(SCOPE_OF).flat();
			for (const route of listRoutes) expect(named, route).toContain(route);
			for (const [scope, routes] of Object.entries(SCOPE_OF)) {
				for (const route of routes) {
					expect(scopeOfRoute(route), route).toBe(scope);
					const detail = `${route}/[name]`;
					if (detail in PAGE_DEFINITIONS) expect(scopeOfRoute(detail), detail).toBe(scope);
				}
			}
		});

		it('offers All only on the pages that list objects', () => {
			for (const route of ['/agents', '/crews', '/skills', '/fitness', '/ragsources', '/busaccesses']) expect(listsObjects(route), route).toBe(true);
			for (const route of ['/', '/conversations', '/discussions', '/crew-memory', '/topology', '/moot']) expect(listsObjects(route), route).toBe(false);
		});
	});
});
