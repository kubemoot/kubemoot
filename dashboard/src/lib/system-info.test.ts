import { beforeEach, describe, expect, it, vi } from 'vitest';
import { componentVersionsBlock, loadComponentVersions, resetComponentVersions, uptimeLabel } from './system-info.js';

const info = { release: '', operatorVersion: '1.2.3', operatorImage: 'img:1', operatorStartedAt: '2026-12-18T09:00:00Z' };
const now = Date.parse('2026-12-18T10:30:00Z');

describe('uptimeLabel', () => {
	it.each([
		['2026-12-18T10:29:30Z', '30s'],
		['2026-12-18T10:27:00Z', '3m 0s'],
		['2026-12-18T10:00:00Z', '30m'],
		['2026-12-18T07:00:00Z', '3h 30m'],
		['2026-12-16T05:30:00Z', '2d 5h']
	])('%s is %s', (started, label) => {
		expect(uptimeLabel(started, now)).toBe(label);
	});
	it('is null when unknown or not a date', () => {
		expect(uptimeLabel('', now)).toBeNull();
		expect(uptimeLabel('soon', now)).toBeNull();
	});
});

describe('componentVersionsBlock', () => {
	it('lists the components', () => {
		const block = componentVersionsBlock(info, '0.5.0', now);
		expect(block).toContain('Kubemoot:  not reported');
		expect(block).toContain('Dashboard: v0.5.0');
		expect(block).toContain('Operator:  v1.2.3 (img:1)');
		expect(block).toContain('Uptime:    1h 30m (started ');
	});
	it('says unknown without the operator report', () => {
		const block = componentVersionsBlock(null, 'unknown', now);
		expect(block).toContain('Operator:  unknown');
		expect(block).toContain('Dashboard: version unknown');
		expect(block).toContain('Uptime:    unknown');
	});
});

describe('loadComponentVersions', () => {
	beforeEach(resetComponentVersions);
	const answer = (body: unknown): Response => ({ ok: true, json: () => Promise.resolve(body) }) as Response;

	it('reads once and keeps the answer', async () => {
		const fetcher = vi.fn((url: string) => Promise.resolve( (url.includes('system-info') ? answer(info) : answer({ version: '0.5.0' }))));
		const first = await loadComponentVersions(fetcher);
		await loadComponentVersions(fetcher);
		expect(first).toEqual({ info, dashboardVersion: '0.5.0' });
		expect(fetcher).toHaveBeenCalledTimes(2);
	});

	it('does not keep a failed read', async () => {
		const down = vi.fn((): Promise<Response> => Promise.reject(new TypeError('Failed to fetch')));
		expect((await loadComponentVersions(down)).info).toBeNull();
		const up = vi.fn((url: string) => Promise.resolve( (url.includes('system-info') ? answer(info) : answer({ version: '1' }))));
		expect((await loadComponentVersions(up)).info).toEqual(info);
	});
});
