import type { RequestHandler } from './$types';
import { readSuiteJson, suiteDoor } from '#lib/server/fitness-door.js';

/**
 * GET /api/kubemoot/crewfitnesssuites/{namespace}/{name}/scores
 *
 * Returns the post-suite DEFER/REFLECTS reference-grounded quality scores for the
 * suite's run as { scenario: score }, plus judging progress. Read through the door of the crew
 * the suite measures from the run's deferred-scores-v2.json checkpoint (written incrementally by
 * the operator's resumable judge pass, one scenario at a time), with a v1 fallback for pre-v2 runs.
 *
 * Response: { scores, complete, judged } - judged < scenario count with
 * complete=false means judging is still in progress (the page shows "judging X");
 * complete=true means the pass finished.
 */
export const GET: RequestHandler = async ({ params }) => {
	const { namespace, name } = params;
	const suite = await suiteDoor(namespace, name);
	if (suite instanceof Response) return suite;
	const empty = { scores: {}, complete: false, judged: 0 };
	if (!suite.runId) return Response.json(empty);
	const prefix = `${namespace}/${name}/${suite.runId}/`;
	const v2 = await readSuiteJson(suite, `${prefix}deferred-scores-v2.json`);
	if (v2 instanceof Response) return v2;
	if (v2.value) {
		const cache = v2.value as { scores?: Record<string, number>; reasons?: Record<string, string>; complete?: boolean };
		const scores = cache.scores ?? {};
		return Response.json({ scores, reasons: cache.reasons ?? {}, complete: !!cache.complete, judged: Object.keys(scores).length });
	}
	// Back-compat: pre-v2 runs stored a bare { scenario: score } map (always final).
	const v1 = await readSuiteJson(suite, `${prefix}deferred-scores-v1.json`);
	if (v1 instanceof Response) return v1;
	if (!v1.value) return Response.json(empty);
	const scores = v1.value as Record<string, number>;
	return Response.json({ scores, complete: true, judged: Object.keys(scores).length });
};
