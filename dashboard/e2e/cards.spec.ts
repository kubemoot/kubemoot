import { test, expect, type Locator } from '@playwright/test';
import { BASE_PATH, COORDINATOR, CREWS, NAMESPACE, openLoaded, pagePath } from './support.js';

// A card opens its object from a click anywhere on it, not only on its title: the title link is stretched over the card.
// jsdom computes no layout, so only a browser can tell that the stretched link really covers the card.

/** A click on the right edge, level with the middle of the card: no title, no inner link. */
async function clickBody(card: Locator): Promise<void> {
	const box = await card.boundingBox();
	if (!box) throw new Error('the card has no box');
	await card.click({ position: { x: box.width - 12, y: box.height / 2 } });
}

test('a click on the body of a Moot card opens the Moot', { tag: '@whole-card-link' }, async ({ page }) => {
	await openLoaded(page, pagePath('/moot'));
	await clickBody(page.getByRole('region', { name: `Moot ${NAMESPACE}` }));
	await expect(page).toHaveURL((url) => url.pathname === `${BASE_PATH}/moot/${NAMESPACE}`);
	await expect(page.getByRole('heading', { level: 1, name: NAMESPACE })).toBeVisible();
});

for (const crew of CREWS) {
	test(`a click on the crew link ${crew} of a Moot card opens that crew`, async ({ page }) => {
		await openLoaded(page, pagePath('/moot'));
		await page.getByRole('region', { name: `Moot ${NAMESPACE}` }).getByRole('link', { name: crew, exact: true }).click();
		await expect(page).toHaveURL((url) => url.pathname === `${BASE_PATH}/crews/${crew}`);
		await expect(page.getByRole('heading', { level: 1, name: crew })).toBeVisible();
	});
}

test('a click on the body of a Crew card opens the crew', { tag: '@whole-card-link' }, async ({ page }) => {
	await openLoaded(page, pagePath('/crews', { namespace: NAMESPACE }));
	const card = page.locator('.crew-card', { has: page.getByRole('link', { name: CREWS[0], exact: true }) });
	await clickBody(card);
	await expect(page).toHaveURL((url) => url.pathname === `${BASE_PATH}/crews/${CREWS[0]}`);
});

test('a click on the body of an Agent card opens the agent', { tag: '@whole-card-link' }, async ({ page }) => {
	await openLoaded(page, pagePath('/agents', { namespace: NAMESPACE }));
	const card = page.locator('.card-stretch', { has: page.getByRole('link', { name: COORDINATOR, exact: true }) });
	await clickBody(card);
	await expect(page).toHaveURL((url) => url.pathname === `${BASE_PATH}/agents/${COORDINATOR}`);
});
