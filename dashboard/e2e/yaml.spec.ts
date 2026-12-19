import { test, expect } from '@playwright/test';
import { PAGE_DEFINITIONS } from '../src/lib/page-definitions.ts';
import { BASE_PATH, openLoaded, pagePath } from './support.js';

// Every detail page that a list links to offers the Description, YAML and JSON views, and the YAML names the object's
// kind and name. The list pages are read from the page definitions and the fixtures declare an object of every kind
// (test/dashboard-browser/fixtures), so a list with no object FAILS. A kind that cannot exist on kind goes in
// CANNOT_EXIST with its reason: it then reports as skipped, never as passed.
const CANNOT_EXIST: Readonly<Record<string, string>> = {
	'/recruitments': 'only the operator creates a Recruitment, on a crew\'s request over the bus; the suite has no crew that asks',
	'/mcpreports': 'the Reports list expands a row in place and links to no detail page, so none is reached from the list'
};
const DETAIL_ROUTES = Object.keys(PAGE_DEFINITIONS).filter((route) => route.endsWith('/[name]'));

for (const detail of DETAIL_ROUTES) {
	const list = detail.replace('/[name]', '');
	test(`a ${list} detail page offers YAML with its kind and name`, { tag: '@every-kind-has-a-view' }, async ({ page }) => {
		await openLoaded(page, pagePath(list));
		const links = page.locator(`main a[href^="${BASE_PATH}${list}/"]`);
		await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
		const reason = CANNOT_EXIST[list];
		// A kind that cannot exist on kind: skipped with its reason, so the report says so.
		if (reason) test.skip(true, reason);
		await expect(links.first(), `${list} lists no object: add one to the fixtures`).toBeVisible();
		const href = await links.first().getAttribute('href');
		const name = decodeURIComponent(new URL(href ?? '', page.url()).pathname.split('/').pop() ?? '');
		await links.first().click();
		await expect(page).toHaveURL((url) => url.pathname.startsWith(`${BASE_PATH}${list}/`));

		const view = page.getByLabel('View', { exact: true });
		for (const option of ['Description', 'YAML', 'JSON']) await expect(view.getByRole('option', { name: option, exact: true })).toHaveCount(1);
		await view.selectOption('YAML');
		const yaml = page.locator('#resource-panel-yaml');
		await expect(yaml).toContainText(/^kind: \S+$/m);
		await expect(yaml).toContainText(`name: ${name}`);
	});
}
