import type { RequestHandler } from './$types';
import { readSuiteJson, suiteDoor } from '#lib/server/fitness-door.js';
import {
	iterationKeys,
	parseIterationKey,
	scenarioLabel,
	summarizeTranscript,
	type IterationResult
} from '#lib/server/fitness-iterations.js';

/**
 * Bounded-concurrency map - reads transcripts in parallel without firing N
 * simultaneous door reads for a large (e.g. 260-iteration) suite.
 */
async function mapLimit<T, R>(items: T[], limit: number, fn: (t: T) => Promise<R>): Promise<R[]> {
	const out: R[] = new Array(items.length);
	let next = 0;
	async function worker() {
		while (next < items.length) {
			const idx = next++;
			out[idx] = await fn(items[idx]);
		}
	}
	await Promise.all(Array.from({ length: Math.min(limit, items.length) }, worker));
	return out;
}

/**
 * GET /api/kubemoot/crewfitnesssuites/{namespace}/{name}/iterations
 *
 * Returns one summary row per iteration (scenario, status, assertions, duration)
 * for the suite's drill-down sub-table. The crew's door reads one object by key and lists none,
 * so the transcripts s{script}-i{iteration}.json a run writes are asked for by key, as the
 * signed-in person, and a key that is not there is no row; each is read for its summary. The
 * full event timeline is fetched lazily via the /transcript endpoint when a row is opened.
 * Children are auto-reaped after a run, so this is transcript-backed.
 */
export const GET: RequestHandler = async ({ params }) => {
	const { namespace, name } = params;
	const suite = await suiteDoor(namespace, name);
	if (suite instanceof Response) return suite;
	const { runId } = suite;
	if (!runId) {
		return Response.json({ iterations: [] });
	}
	const prefix = `${namespace}/${name}/${runId}/`;
	const keys = iterationKeys(prefix, suite.scripts.length, suite.iterations);
	let refused: Response | undefined;
	const found = await mapLimit(keys, 16, async (key) => {
		if (refused) return null;
		const read = await readSuiteJson(suite, key);
		if (read instanceof Response) {
			refused ??= read;
			return null;
		}
		return read.value ? { key, transcript: read.value } : null;
	});
	if (refused) return refused;

	const iterations = found.flatMap((hit) => {
		if (!hit) return [];
		const { scriptIdx, iter } = parseIterationKey(hit.key.slice(prefix.length));
		const result: IterationResult = summarizeTranscript(hit.transcript);
		return [{ key: hit.key, scriptIdx, iter, scenario: scenarioLabel(suite.scripts, scriptIdx), ...result }];
	});
	iterations.sort((a, b) => a.scriptIdx - b.scriptIdx || a.iter - b.iter);
	return Response.json({ runId, iterations });
};
