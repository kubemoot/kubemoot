import { execFileSync } from 'node:child_process';
import { expect, type Page } from '@playwright/test';

/** Where the sign-in leaves the session cookie (playwright.config.ts reads the same file). */
export const STATE_FILE = 'test-results/signed-in.json';

/** The namespace the Moot of the fixtures owns, and the agents and crews in it (test/dashboard-browser/fixtures). */
export const NAMESPACE = process.env.FIXTURE_NAMESPACE ?? 'browser';
export const COORDINATOR = 'alpha-coordinator';
export const GUIDE = 'alpha-guide';
export const CREWS = ['alpha', 'bravo'] as const;

/** The dashboard serves below this path; a spec's own paths are relative to it, without a leading slash. */
export const BASE_PATH = '/dashboard';

export function requireEnv(name: string): string {
	const value = process.env[name];
	if (!value) throw new Error(`${name} is not set; run the suite with test/dashboard-browser/run.sh`);
	return value;
}

/** kubectl against the test cluster (KUBECONFIG is the run's own); returns its output. */
export function kubectl(...args: string[]): string {
	// The kubectl of the machine that runs the suite, found on its PATH as run.sh finds it; no argument is shell text.
	// eslint-disable-next-line sonarjs/no-os-command-from-path -- the test host's own kubectl, never a path from outside
	return execFileSync('kubectl', args, { encoding: 'utf8' });
}

/** The address of a page below the dashboard's base path, from the route of a page definition ('/agents'). */
export function pagePath(route: string, query: Record<string, string> = {}): string {
	const search = new URLSearchParams(query).toString();
	const relative = route.startsWith('/') ? route.slice(1) : route;
	return search === '' ? relative : `${relative}?${search}`;
}

/**
 * Opens a page and waits until the layout has read the signed-in person's namespaces, the state after which
 * the top bar shows its filter. A check that a control is absent is only worth something after this.
 */
export async function openLoaded(page: Page, path: string): Promise<void> {
	const namespaces = page.waitForResponse((r) => r.url().includes('/api/namespaces'));
	await page.goto(path);
	await namespaces;
	await expect(page.getByText('Signed in as')).toBeVisible();
	await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
}
