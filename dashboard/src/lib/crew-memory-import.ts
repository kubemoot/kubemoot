// The Memory page's Import: the request it sends and how it shows the counts. The operator
// reads the OMPI export (the format has one implementation, in Go); nothing here parses it.

import type { CrewScope } from '#lib/crewScope.js';

/** What an import did, by the receipt's statuses. */
export interface ImportCounts {
	accepted: number;
	merged: number;
	replaced: number;
	refused: number;
	tombstones: number;
}

/** One refused object: its identifier and why. Never the text. */
export interface ImportResult {
	identifier: string;
	status: string;
	reason?: string;
}

/** The operator's answer to an import, or to a dry run of one. */
export interface MemoryImportReport {
	dryRun: boolean;
	counts: ImportCounts;
	results: ImportResult[];
}

/** The query string of an import request for a crew's scope or the Moot's; the crew is the one the request comes through. */
export function importQuery(scope: CrewScope, options: { dryRun: boolean; memoryScope?: 'crew' | 'moot' }): string {
	const q = new URLSearchParams({ namespace: scope.namespace, crew: scope.crew });
	if (options.memoryScope === 'moot') q.set('scope', 'moot');
	q.set('dryRun', String(options.dryRun));
	return q.toString();
}

const COUNT_KEYS = ['accepted', 'merged', 'replaced', 'refused', 'tombstones'] as const;

/** The report in a response body, or null when the body is not one. */
export function parseImportReport(data: unknown): MemoryImportReport | null {
	const o = data as Record<string, unknown> | null;
	const c = o?.counts as Record<string, unknown> | undefined;
	if (!o || !c || !COUNT_KEYS.every((k) => typeof c[k] === 'number')) return null;
	const results = Array.isArray(o.results) ? (o.results as ImportResult[]) : [];
	return { dryRun: o.dryRun === true, counts: c as unknown as ImportCounts, results };
}

function plural(n: number, one: string, many: string): string {
	return `${n} ${n === 1 ? one : many}`;
}

/** One line for the person: what an import did, or what it would do. */
export function importSummary(report: MemoryImportReport): string {
	const { accepted, merged, replaced, refused, tombstones } = report.counts;
	const verb = report.dryRun ? 'would be' : 'were';
	const parts = [`${plural(accepted, 'fact', 'facts')} ${verb} added`, `${replaced} replaced`, `${merged} already there`, `${refused} refused`];
	if (tombstones > 0) parts.push(`${plural(tombstones, 'forgotten memory', 'forgotten memories')} honored`);
	return `${parts.join(', ')}.`;
}

/** The refused objects with their reasons, for the list under the counts. */
export function refusals(report: MemoryImportReport): ImportResult[] {
	return report.results.filter((r) => r.status === 'refused');
}

/** Sends the file; throws the server's message when the import could not be done. */
export async function postImport(
	fetchFn: typeof fetch,
	endpoint: string,
	scope: CrewScope,
	file: Blob,
	options: { dryRun: boolean; memoryScope?: 'crew' | 'moot' }
): Promise<MemoryImportReport> {
	const res = await fetchFn(`${endpoint}?${importQuery(scope, options)}`, { method: 'POST', body: file });
	const data = await res.json().catch(() => null);
	if (!res.ok) throw new Error((data as { error?: string } | null)?.error ?? `Import failed (${res.status})`);
	const report = parseImportReport(data);
	if (!report) throw new Error('The import report was not understood');
	return report;
}
