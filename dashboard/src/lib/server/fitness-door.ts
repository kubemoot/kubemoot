// A fitness suite's stored artifacts (transcripts, judge scores) are read through the door of the
// crew the suite measures, as the signed-in person, never from NATS: the dashboard's NATS
// credential is the observer of the cluster account and reads no object store.

import { kubeFailure } from './k8s/errors.js';
import { getCrewFitnessSuite } from './k8s/index.js';
import { doorPath, readJsonThroughDoor } from './crew-door.js';
import { gateRequest } from './gateway.js';
import { guardNamespace } from './scope.js';

export interface SuiteDoor {
	namespace: string;
	name: string;
	/** The crew whose door serves the suite's artifacts. */
	crew: string;
	runId: string | undefined;
	scripts: { testRef?: string }[];
	iterations: number;
}

/**
 * The suite and the crew it measures, after the checks every door read makes (the namespace is
 * served, the caller may get the crew), or the response to send when one fails.
 */
export async function suiteDoor(namespace: string, name: string): Promise<SuiteDoor | Response> {
	const hidden = await guardNamespace(namespace);
	if (hidden) return hidden;
	let suite;
	try {
		suite = await getCrewFitnessSuite(namespace, name);
	} catch (e) {
		return kubeFailure(e, 'Failed to read the suite');
	}
	const crew = suite.spec?.crewRef;
	if (!crew) return Response.json({ error: 'the suite names no crew' }, { status: 404 });
	const stopped = await gateRequest(namespace, crew);
	if (stopped) return stopped;
	return {
		namespace,
		name,
		crew,
		runId: suite.status?.runId,
		scripts: suite.spec.scripts ?? [],
		iterations: suite.spec.iterations ?? 0
	};
}

/** One stored JSON object of the suite through the crew's door: parsed, null when absent, or the response to send. */
export function readSuiteJson(suite: SuiteDoor, key: string): Promise<{ value: unknown } | Response> {
	return readJsonThroughDoor(suite.namespace, suite.crew, doorPath.fitnessArtifact(suite.crew, key));
}
