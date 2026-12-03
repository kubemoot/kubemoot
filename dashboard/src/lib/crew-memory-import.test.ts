import { describe, expect, it, vi } from 'vitest';
import { importQuery, importSummary, parseImportReport, postImport, refusals, type MemoryImportReport } from './crew-memory-import';

const scope = { namespace: 'pilot', crew: 'homelab-pilot' };
const report: MemoryImportReport = {
	dryRun: false,
	counts: { accepted: 2, merged: 1, replaced: 0, refused: 1, tombstones: 1 },
	results: [
		{ identifier: 'a', status: 'accepted' },
		{ identifier: 'gone', status: 'refused', reason: 'forgotten: a tombstone says it was forgotten' }
	]
};

describe('importQuery', () => {
	it("names the crew for the crew's scope and the dry run", () => {
		expect(importQuery(scope, { dryRun: true })).toBe('namespace=pilot&crew=homelab-pilot&dryRun=true');
	});

	it("names the crew the request comes through for the Moot's scope too", () => {
		expect(importQuery(scope, { dryRun: false, memoryScope: 'moot' })).toBe('namespace=pilot&crew=homelab-pilot&scope=moot&dryRun=false');
	});
});

describe('parseImportReport', () => {
	it('reads the counts and the receipt', () => {
		expect(parseImportReport({ dryRun: true, counts: report.counts, results: report.results })).toMatchObject({ dryRun: true, counts: report.counts });
	});

	it('refuses a body that is not a report', () => {
		for (const body of [null, {}, { counts: { accepted: 'x' } }, { counts: { accepted: 1 } }]) expect(parseImportReport(body)).toBeNull();
	});
});

describe('importSummary', () => {
	it('says what happened, with the forgotten memories honored', () => {
		expect(importSummary(report)).toBe('2 facts were added, 0 replaced, 1 already there, 1 refused, 1 forgotten memory honored.');
	});

	it('says what would happen for a dry run, and says nothing of tombstones when there are none', () => {
		const dry = { ...report, dryRun: true, counts: { ...report.counts, accepted: 1, tombstones: 0 } };
		expect(importSummary(dry)).toBe('1 fact would be added, 0 replaced, 1 already there, 1 refused.');
	});
});

describe('refusals', () => {
	it('keeps only the refused objects', () => {
		expect(refusals(report).map((r) => r.identifier)).toEqual(['gone']);
	});
});

describe('postImport', () => {
	const answer = (body: unknown, status = 200) => vi.fn().mockResolvedValue({ ok: status < 400, status, json: async () => body });

	it('posts the file and returns the report', async () => {
		const fetchFn = answer(report);
		const file = new Blob(['zip']);
		expect(await postImport(fetchFn, '/api/import', scope, file, { dryRun: true })).toMatchObject({ counts: report.counts });
		expect(fetchFn).toHaveBeenCalledWith('/api/import?namespace=pilot&crew=homelab-pilot&dryRun=true', { method: 'POST', body: file });
	});

	it("throws the server's message, and a fixed one for a body that is not a report", async () => {
		await expect(postImport(answer({ error: 'not an OMPI export' }, 400), '/i', scope, new Blob([]), { dryRun: false })).rejects.toThrow('not an OMPI export');
		await expect(postImport(answer({ nope: 1 }), '/i', scope, new Blob([]), { dryRun: false })).rejects.toThrow('not understood');
	});
});
