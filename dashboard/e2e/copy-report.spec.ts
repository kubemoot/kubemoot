import { test, expect } from '@playwright/test';
import { NAMESPACE, kubectl, openLoaded, pagePath, requireEnv } from './support.js';

// "Copy report" turns an error into text a person pastes into an issue. It must not carry anything that opens
// the cluster: the bearer token, the kubeconfig's context name, or the API server's address.
test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

/** What must never be in a report: the token, the context of the kubeconfig and the address of the API server. */
function secrets(): Record<string, string> {
	const server = kubectl('config', 'view', '--minify', '-o', 'jsonpath={.clusters[0].cluster.server}').trim();
	return {
		'the bearer token': requireEnv('DASHBOARD_TOKEN'),
		'the kubeconfig context': kubectl('config', 'current-context').trim(),
		'the API server address': server,
		'the API server host and port': new URL(server).host
	};
}

test('the copied report of an error holds no token, context name or server address', { tag: '@copy-report-scrubbed' }, async ({ page }) => {
	// A page for an object that does not exist: the dashboard shows the error and offers its report.
	await openLoaded(page, pagePath('/agents/no-such-agent', { namespace: NAMESPACE }));
	await page.getByRole('button', { name: 'Copy report' }).click();
	await expect(page.getByRole('button', { name: 'Report copied' })).toBeVisible();

	const report = await page.evaluate(() => navigator.clipboard.readText());
	expect(report.length).toBeGreaterThan(0);
	expect(report).toContain('no-such-agent');
	for (const [what, value] of Object.entries(secrets())) {
		expect(value.length, `${what} is known to the test`).toBeGreaterThan(0);
		expect(report, `the report holds ${what}`).not.toContain(value);
	}
	expect(report).not.toMatch(/bearer/i);
});
