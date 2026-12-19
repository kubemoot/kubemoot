import { chromium, expect, type FullConfig } from '@playwright/test';
import { STATE_FILE, requireEnv } from './support.js';

// Signs in once, the way a person does: pastes a ServiceAccount token into the sign-in page. Every spec reuses the
// session cookie it leaves in STATE_FILE.
export default async function globalSetup(config: FullConfig) {
	const baseURL = config.projects[0]?.use.baseURL;
	const browser = await chromium.launch();
	const page = await browser.newPage({ baseURL });
	await page.goto('signin');
	await page.getByLabel('Bearer token').fill(requireEnv('DASHBOARD_TOKEN'));
	await page.getByRole('button', { name: 'Sign in', exact: true }).click();
	await expect(page.getByText('Signed in as')).toBeVisible();
	await page.context().storageState({ path: STATE_FILE });
	await browser.close();
}
