import { describe, expect, it } from 'vitest';
import { ago, healthNote, healthRows } from './engine-health';

const NOW = Date.parse('2026-11-29T12:00:00Z');
const at = (msAgo: number) => new Date(NOW - msAgo).toISOString();

describe('ago', () => {
	it('says how long ago in the largest whole unit', () => {
		expect(ago(at(5_000), NOW)).toBe('just now');
		expect(ago(at(3 * 60_000), NOW)).toBe('3 min ago');
		expect(ago(at(2 * 3_600_000), NOW)).toBe('2 h ago');
		expect(ago(at(5 * 24 * 3_600_000), NOW)).toBe('2026-11-24');
	});

	it('does not guess at a time it cannot read', () => {
		expect(ago(undefined, NOW)).toBe('at an unknown time');
		expect(ago('garbage', NOW)).toBe('at an unknown time');
	});
});

describe('healthRows', () => {
	it('lists the figures the engine reported with when they were read', () => {
		const rows = healthRows(
			{ requestsRunning: 4, requestsWaiting: 0, kvCacheUsagePercent: 50, generationTokensPerSecond: 42, observedAt: at(60_000) },
			NOW
		);
		expect(rows).toEqual([
			{ label: 'Requests', value: '4 running, 0 waiting' },
			{ label: 'KV cache', value: '50% in use' },
			{ label: 'Generation', value: '42 tokens/s' },
			{ label: 'Read', value: '1 min ago' }
		]);
	});

	it('leaves out a figure the engine did not report, and keeps a reported 0', () => {
		const rows = healthRows({ requestsRunning: 0, observedAt: at(0) }, NOW);
		expect(rows.map((r) => r.label)).toEqual(['Requests', 'Read']);
		expect(rows[0].value).toBe('0 running');
	});

	it('has no rows without a reading', () => {
		expect(healthRows(undefined, NOW)).toEqual([]);
		expect(healthRows({ unknownSince: at(1000) }, NOW)).toEqual([]);
		expect(healthRows({ message: 'none' }, NOW)).toEqual([]);
	});
});

describe('healthNote', () => {
	it('says since when the health is unknown, not that anything failed', () => {
		expect(healthNote({ unknownSince: at(10 * 60_000) }, NOW)).toBe('Health unknown since 10 min ago');
	});

	it('gives the reason there are no figures when the engine reports none', () => {
		expect(healthNote({ message: 'The engine reports no figures' }, NOW)).toBe('The engine reports no figures');
	});

	it('has no note when there are figures or nothing', () => {
		expect(healthNote({ observedAt: at(0) }, NOW)).toBeUndefined();
		expect(healthNote(undefined, NOW)).toBeUndefined();
	});
});
