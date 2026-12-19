import { test, expect } from '@playwright/test';
import { CREWS, NAMESPACE, openLoaded, pagePath } from './support.js';

// With no conversation open, Conversations offers a new one: the ask box is centred under "Ask the <crew> crew".
// The suite has no model, so it never sends a question.
test('with no conversation open the ask box is centred and says what a question starts', async ({ page }) => {
	await openLoaded(page, pagePath('/conversations', { namespace: NAMESPACE, crew: CREWS[0] }));
	const heading = page.getByRole('heading', { level: 2, name: `Ask the ${CREWS[0]} crew` });
	await expect(heading).toBeVisible();
	await expect(page.getByText('Your question starts a new conversation.')).toBeVisible();

	const box = page.getByRole('textbox', { name: `Ask the ${CREWS[0]} crew` });
	const note = page.getByText('Your question starts a new conversation.');
	const [headingBox, askBox, sendBox, noteBox, pane] = await Promise.all([
		heading.boundingBox(),
		box.boundingBox(),
		page.getByRole('button', { name: 'Ask', exact: true }).boundingBox(),
		note.boundingBox(),
		page.locator('.detail').boundingBox()
	]);
	if (!headingBox || !askBox || !sendBox || !noteBox || !pane) throw new Error('a box is missing');
	// Across: the box and its send button leave the same room on the left and the right of the pane.
	const left = askBox.x - pane.x;
	const right = pane.x + pane.width - (sendBox.x + sendBox.width);
	expect(Math.abs(left - right)).toBeLessThan(4);
	// Down: the heading, the box and the note together sit in the middle of the pane, not at its bottom edge, where
	// the reply box sits once a conversation is open.
	const above = headingBox.y - pane.y;
	const below = pane.y + pane.height - (noteBox.y + noteBox.height);
	expect(Math.abs(above - below)).toBeLessThan(pane.height * 0.1);
});

test('the New conversation button has its tooltip', async ({ page }) => {
	await openLoaded(page, pagePath('/conversations', { namespace: NAMESPACE, crew: CREWS[0] }));
	const button = page.getByRole('button', { name: 'New conversation' });
	await button.hover();
	await expect(page.getByRole('tooltip')).toHaveText('Start a new conversation with the crew');
	await expect(button).toHaveAccessibleDescription('Start a new conversation with the crew');
});
