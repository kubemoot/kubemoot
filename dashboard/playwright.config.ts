import { defineConfig, devices } from '@playwright/test';

// The browser suite: the real dashboard in Chromium against a real Kubemoot on kind (test/dashboard-browser/run.sh
// starts both and sets DASHBOARD_URL and DASHBOARD_TOKEN). It runs in the Staging workflow, never per pull request,
// and is not part of `npm test` (vitest reads src/ only). One worker: the specs patch the objects they watch.
export default defineConfig({
	testDir: './e2e',
	globalSetup: './e2e/global-setup.ts',
	fullyParallel: false,
	workers: 1,
	retries: 0,
	timeout: 60_000,
	expect: { timeout: 20_000 },
	reporter: [['list'], ['html', { open: 'never', outputFolder: 'playwright-report' }]],
	outputDir: 'test-results',
	use: {
		// The dashboard serves under /dashboard; the trailing slash makes a spec's relative path ('moot') resolve below it.
		baseURL: `${process.env.DASHBOARD_URL}/dashboard/`,
		storageState: 'test-results/signed-in.json',
		trace: 'retain-on-failure',
		...devices['Desktop Chrome']
	}
});
