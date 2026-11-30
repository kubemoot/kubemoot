// What the operator read from an engine's own metrics, as rows a model server tile and its page show.
// The figures come from the status as written; nothing is judged or mapped here.

import type { EngineHealth } from './types/kubemoot.js';

export interface HealthRow {
	label: string;
	value: string;
}

/** How long ago a time was: "just now", "3 min ago", "2 h ago", or the date for older. */
export function ago(iso: string | undefined, now: number): string {
	const at = iso ? Date.parse(iso) : Number.NaN;
	if (Number.isNaN(at)) return 'at an unknown time';
	const minutes = Math.floor(Math.max(0, now - at) / 60_000);
	if (minutes < 1) return 'just now';
	if (minutes < 60) return `${minutes} min ago`;
	const hours = Math.floor(minutes / 60);
	return hours < 48 ? `${hours} h ago` : new Date(at).toISOString().slice(0, 10);
}

function requests(h: EngineHealth): string | undefined {
	const parts = [
		h.requestsRunning === undefined ? '' : `${h.requestsRunning} running`,
		h.requestsWaiting === undefined ? '' : `${h.requestsWaiting} waiting`
	].filter(Boolean);
	return parts.length > 0 ? parts.join(', ') : undefined;
}

/** The figures the engine reported, in order; a figure it did not report has no row. */
export function healthRows(health: EngineHealth | undefined, now: number): HealthRow[] {
	if (!health?.observedAt) return [];
	const rows: [string, string | undefined][] = [
		['Requests', requests(health)],
		['KV cache', health.kvCacheUsagePercent === undefined ? undefined : `${health.kvCacheUsagePercent}% in use`],
		['Generation', health.generationTokensPerSecond === undefined ? undefined : `${health.generationTokensPerSecond} tokens/s`],
		['Read', ago(health.observedAt, now)]
	];
	return rows.flatMap(([label, value]) => (value === undefined ? [] : [{ label, value }]));
}

/** A plain line when there are no figures: why the engine gave none, or since when they are unknown. */
export function healthNote(health: EngineHealth | undefined, now: number): string | undefined {
	if (health?.unknownSince) return `Health unknown since ${ago(health.unknownSince, now)}`;
	return health?.message || undefined;
}
