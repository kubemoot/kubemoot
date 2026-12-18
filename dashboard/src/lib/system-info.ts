import { resolve } from '$app/paths';
import { fetchDashboardVersion, releaseLabel, versionLabel } from '#lib/dashboard-version.js';

/** What the operator reports about the Kubemoot components. */
export interface SystemInfo {
	/** The Kubemoot release from the KubemootConfig status, or "" when not reported. */
	release: string;
	operatorVersion: string;
	operatorImage: string;
	/** ISO-8601 timestamp of the running operator pod's startTime, or "". */
	operatorStartedAt: string;
}

/**
 * The uptime as the largest reasonable two-unit string: "3h 42m", "2d 5h", "45s" (under a minute),
 * "1m 12s" (under 5 minutes). Null when the start time is unknown or not a date.
 */
export function uptimeLabel(startedAt: string | undefined, now: number): string | null {
	if (!startedAt) return null;
	const startedMs = new Date(startedAt).getTime();
	if (Number.isNaN(startedMs)) return null;
	const seconds = Math.max(0, Math.floor((now - startedMs) / 1000));
	if (seconds < 60) return `${seconds}s`;
	const minutes = Math.floor(seconds / 60);
	if (minutes < 5) return `${minutes}m ${seconds % 60}s`;
	if (minutes < 60) return `${minutes}m`;
	const hours = Math.floor(minutes / 60);
	if (hours < 24) return `${hours}h ${minutes % 60}m`;
	return `${Math.floor(hours / 24)}d ${hours % 24}h`;
}

/** The operator's start time in the reader's locale; the raw text when it is not a date. */
export function startedAtAbsolute(startedAt: string | undefined): string {
	if (!startedAt) return '';
	try {
		return new Date(startedAt).toLocaleString();
	} catch {
		return startedAt;
	}
}

const parenthetical = (text: string | undefined) => (text ? ` (${text})` : '');

/** The component versions as a plain block, for pasting into a support request or an issue. */
export function componentVersionsBlock(info: SystemInfo | null, dashboardVersion: string, now: number): string {
	const operatorLine = info ? `Operator:  v${info.operatorVersion}${parenthetical(info.operatorImage)}` : 'Operator:  unknown';
	const uptime = uptimeLabel(info?.operatorStartedAt, now);
	const started = startedAtAbsolute(info?.operatorStartedAt);
	const startedNote = started ? `started ${started}` : undefined;
	const uptimeLine = uptime ? `Uptime:    ${uptime}${parenthetical(startedNote)}` : 'Uptime:    unknown';
	const releaseText = info ? releaseLabel(info.release) : 'unknown';
	return ['Kubemoot components', `Kubemoot:  ${releaseText}`, `Dashboard: ${versionLabel(dashboardVersion)}`, operatorLine, uptimeLine].join('\n');
}

/** The operator's report, or null when it cannot be read. */
export async function fetchSystemInfo(fetcher: (url: string) => Promise<Response> = fetch): Promise<SystemInfo | null> {
	try {
		const res = await fetcher(resolve('/api/kubemoot/system-info'));
		return res.ok ? ((await res.json()) as SystemInfo) : null;
	} catch {
		return null;
	}
}

export interface ComponentVersions {
	info: SystemInfo | null;
	dashboardVersion: string;
}

let cached: Promise<ComponentVersions> | null = null;

/**
 * The versions an error report holds, read once and kept: the report is built in a click handler, so
 * the answer must already be there. A failed read is not kept, so the next error asks again.
 */
export function loadComponentVersions(fetcher: (url: string) => Promise<Response> = fetch): Promise<ComponentVersions> {
	cached ??= Promise.all([fetchSystemInfo(fetcher), fetchDashboardVersion(fetcher, resolve('/api/version'))]).then(([info, dashboardVersion]) => {
		if (info === null) cached = null;
		return { info, dashboardVersion };
	});
	return cached;
}

/** Forgets the kept versions (tests). */
export function resetComponentVersions(): void {
	cached = null;
}
