import { test, expect } from '@playwright/test';
import { menuLabel, type PageRoute } from '../src/lib/page-definitions.ts';
import { openLoaded, pagePath } from './support.js';

// The left menu lists what contains what, outermost first: a Moot archetype shapes the crews of a Moot, a Moot
// holds Crews and a Crew holds Agents. Each pair is [earlier, later].
const BEFORE: ReadonlyArray<readonly [PageRoute, PageRoute]> = [
	['/mootarchetypes', '/crewarchetypes'],
	['/moot', '/crews'],
	['/crews', '/agents']
];

test('the menu lists the containing kind before the contained one', async ({ page }) => {
	await openLoaded(page, pagePath('/'));
	const labels = (await page.locator('nav .nav-link').allInnerTexts()).map((label) => label.trim());
	const position = (route: PageRoute) => labels.indexOf(menuLabel(route));
	for (const [earlier, later] of BEFORE) {
		expect(position(earlier), `${menuLabel(earlier)} is in the menu`).toBeGreaterThanOrEqual(0);
		expect(position(later), `${menuLabel(later)} is in the menu`).toBeGreaterThanOrEqual(0);
		expect(position(earlier), `${menuLabel(earlier)} before ${menuLabel(later)}`).toBeLessThan(position(later));
	}
});
