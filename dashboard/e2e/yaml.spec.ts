import { test, expect } from '@playwright/test';
import { PAGE_DEFINITIONS } from '../src/lib/page-definitions.ts';
import { BASE_PATH, openLoaded, pagePath } from './support.js';

// Every detail page that a list links to offers the Description, YAML and JSON views, and the YAML names the object's
// kind and name. The list pages are read from the page definitions; a list with no object in the fixtures is
// recorded as skipped in the report, so a kind that the fixtures miss is visible.
const DETAIL_ROUTES = Object.keys(PAGE_DEFINITIONS).filter((route) => route.endsWith('/[name]'));

for (const detail of DETAIL_ROUTES) {
	const list = detail.replace('/[name]', '');
	test(`a ${list} detail page offers YAML with its kind and name`, async ({ page }) => {
		await openLoaded(page, pagePath(list));
		const links = page.locator(`main a[href^="${BASE_PATH}${list}/"]`);
		await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
		if ((await links.count()) === 0) {
			// Visible in the report: a kind the fixtures hold no object of is not covered by this run.
			test.info().annotations.push({ type: 'not covered', description: `no ${list} object in the fixtures to open` });
			return;
		}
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
