import { test, expect, type Locator, type Page } from '@playwright/test';
import { COORDINATOR, GUIDE, NAMESPACE, kubectl, openLoaded, pagePath } from './support.js';

const MARKER = 'BROWSER-TEST-LIVE-EDIT';

/** A text with every run of whitespace as one space: the page renders markdown, which folds lines. */
const squeezed = (text: string) => text.replaceAll(/\s+/g, ' ').trim();

const openAgent = (page: Page, name: string) => openLoaded(page, pagePath(`/agents/${name}`, { namespace: NAMESPACE }));

/** The system group of the "As sent" view: the files joined into the system prompt, numbered in their order. */
const systemGroup = (page: Page) => page.locator('details.sent-group', { hasText: 'the system prompt' }).first();

/** The text of a file's body as the person reads it. */
const bodyText = async (file: Locator) => ((await file.locator('.file-body pre, .file-body .markdown').first().textContent()) ?? '').trim();

test('As sent numbers the system files in the order of the agent system.txt', { tag: '@prompt-order-from-operator' }, async ({ page }) => {
	await openAgent(page, COORDINATOR);
	const files = systemGroup(page).locator('details.file');
	await expect(files.first()).toBeVisible();

	// Numbers run 1..N with no gap, and the totals line is there.
	const numbers = (await files.locator('.number').allInnerTexts()).map((n) => n.trim());
	// The chart's base and archetype files and the crew's own: several, not one.
	expect(numbers.length).toBeGreaterThan(2);
	expect(numbers).toEqual(numbers.map((_, i) => `${i + 1}.`));
	await expect(page.getByText(/A call carries about [\d,]+ (to [\d,]+ )?tokens of instructions/)).toBeVisible();

	// The numbered texts, joined as the operator joins them, are the system.txt of the agent's policy ConfigMap.
	for (const file of await files.all()) await file.locator('summary').click();
	const texts: string[] = [];
	for (const file of await files.all()) texts.push(await bodyText(file));
	expect(texts.every((text) => text.length > 0)).toBe(true);
	const policy = kubectl('-n', NAMESPACE, 'get', 'configmap', `${COORDINATOR}-policy`, '-o', 'jsonpath={.data.system\\.txt}');
	expect(squeezed(texts.join('\n\n'))).toBe(squeezed(policy));
});

test('an open prompt file stays open when the agent changes under the page', { tag: '@expanded-file-survives' }, async ({ page }) => {
	await openAgent(page, GUIDE);
	const file = page.locator('details.file', { hasText: 'AGENT.md' }).first();
	await file.locator('summary').click();
	await expect(file).toHaveJSProperty('open', true);
	// A mark on the window is lost if the page reloads.
	await page.evaluate(() => ((window as unknown as { liveMark: string }).liveMark = 'kept'));

	const original = kubectl('-n', NAMESPACE, 'get', 'promptmodule', GUIDE, '-o', 'jsonpath={.spec.content}');
	const patch = (content: string) =>
		kubectl('-n', NAMESPACE, 'patch', 'promptmodule', GUIDE, '--type', 'json', '-p', JSON.stringify([{ op: 'replace', path: '/spec/content', value: content }]));
	patch(`${original}\nASSERT ${MARKER}\n`);
	try {
		// The operator rewrites the agent's policy and the page's next read shows the new text in the file that is open.
		await expect(file).toContainText(MARKER, { timeout: 90_000 });
		await expect(file).toHaveJSProperty('open', true);
		expect(await page.evaluate(() => (window as unknown as { liveMark?: string }).liveMark)).toBe('kept');
	} finally {
		patch(original);
	}
});
