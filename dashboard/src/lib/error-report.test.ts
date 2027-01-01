import { describe, expect, it } from 'vitest';
import { buildErrorReport, issueUrl, pathOnly } from './error-report.js';

const now = new Date('2026-12-18T10:00:00.000Z');
const versions = {
	info: { release: '0.99.0', operatorVersion: '0.99.0', operatorImage: 'ghcr.io/kubemoot/operator:0.99.0', operatorStartedAt: '' },
	dashboardVersion: '0.99.1'
};
const base = { page: '/dashboard/crews?token=abc123&user=jon', now, userAgent: 'TestAgent/1.0', versions };

describe('buildErrorReport', () => {
	it('holds the message, the call, status, reason, page, time, browser and versions', () => {
		const report = buildErrorReport({
			...base,
			failure: { message: 'forbidden', status: 403 },
			request: { method: 'GET', path: '/api/kubemoot/crews?namespace=team-a&token=secret' }
		});
		expect(report).toContain('Error:     forbidden');
		expect(report).toContain('Attempted: GET /api/kubemoot/crews\n');
		expect(report).toContain('Status:    403');
		expect(report).toContain('Likely:    Your Kubernetes permissions do not allow this.');
		expect(report).toContain('Page:      /dashboard/crews\n');
		expect(report).toContain('Time:      2026-12-18T10:00:00.000Z');
		expect(report).toContain('Browser:   TestAgent/1.0');
		expect(report).toContain('Kubemoot:  v0.99.0');
		expect(report).toContain('Dashboard: v0.99.1');
		expect(report).toContain('ghcr.io/kubemoot/operator:0.99.0');
	});

	it('never holds a query value, a token or a cookie', () => {
		const report = buildErrorReport({
			...base,
			failure: { message: 'x', status: 500 },
			request: { method: 'GET', path: '/api/x?namespace=team-a&token=secret#frag' }
		});
		for (const leaked of ['secret', 'abc123', 'jon', 'team-a', 'frag']) expect(report).not.toContain(leaked);
		expect(report.toLowerCase()).not.toContain('cookie');
	});

	it('says when nothing was recorded and when no answer came', () => {
		const report = buildErrorReport({ ...base, failure: { message: 'Failed to fetch' }, versions: null });
		expect(report).toContain('Attempted: not recorded');
		expect(report).toContain('Status:    none');
		expect(report).toContain('could not be reached');
		expect(report).toContain('Kubemoot components: not read');
	});
});

describe('pathOnly', () => {
	it('drops the query and the fragment', () => {
		expect(pathOnly('/a/b?x=1')).toBe('/a/b');
		expect(pathOnly('/a/b#c')).toBe('/a/b');
		expect(pathOnly('/a/b')).toBe('/a/b');
	});
});

describe('issueUrl', () => {
	it('carries the title and the report, encoded', () => {
		const url = new URL(issueUrl('Failed to fetch', 'line one\nline two'));
		expect(url.origin + url.pathname).toBe('https://github.com/kubemoot/kubemoot/issues/new');
		expect(url.searchParams.get('title')).toBe('Dashboard error: Failed to fetch');
		expect(url.searchParams.get('body')).toBe('line one\nline two');
	});

	it('cuts on code points, never inside an emoji', () => {
		for (let pad = 0; pad < 4; pad++) {
			const url = issueUrl('x'.repeat(pad) + '\u{1F600}'.repeat(3), 'a'.repeat(pad) + '\u{1F600}'.repeat(3000));
			expect(() => decodeURIComponent(url)).not.toThrow();
		}
		const title = new URL(issueUrl('\u{1F600}'.repeat(200), 'r')).searchParams.get('title') ?? '';
		expect(Array.from(title)).toHaveLength(120);
	});

	it('stays under 6000 characters and says the report was cut', () => {
		const url = issueUrl('big', 'x'.repeat(20000));
		expect(url.length).toBeLessThan(6000);
		expect(new URL(url).searchParams.get('body')).toContain('[report cut short]');
	});
});
