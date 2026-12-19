import { test, expect, type Page } from '@playwright/test';
import { PAGE_DEFINITIONS, type PageScope } from '../src/lib/page-definitions.ts';
import { openLoaded, pagePath } from './support.js';

// Which selectors of the top bar each scope has: the Moot and Crew selectors for a crew page, the Moot selector for
// a moot page, the Namespace menu for shared infrastructure and nothing for a page with no owner.
const FILTERS = ['Moot:', 'Crew:', 'Namespace:'] as const;
type Filter = (typeof FILTERS)[number];
const SHOWN: Record<PageScope, readonly Filter[]> = {
	crew: ['Moot:', 'Crew:'],
	moot: ['Moot:'],
	namespace: ['Namespace:'],
	none: []
};

// The list pages: a detail page has the scope of its list page and filters nothing itself (a Playwright run of the
// list pages covers a page added to the definitions without editing this file). The sign-in page has no top bar.
const LIST_PAGES = Object.entries(PAGE_DEFINITIONS).filter(([route]) => !route.includes('[') && route !== '/signin');

function filter(page: Page, name: Filter) {
	return page.locator('header.topbar').getByLabel(name);
}

for (const [route, definition] of LIST_PAGES) {
	test(`${route} shows ${SHOWN[definition.scope].join(' and ') || 'no filter'}`, { tag: '@one-filter-per-page' }, async ({ page }) => {
		await openLoaded(page, pagePath(route));
		for (const name of FILTERS) {
			if (SHOWN[definition.scope].includes(name)) await expect(filter(page, name)).toBeVisible();
			else await expect(filter(page, name)).toHaveCount(0);
		}
	});
}
