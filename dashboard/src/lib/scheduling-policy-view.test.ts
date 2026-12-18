import { describe, expect, it } from 'vitest';
import { crewSchedulingPolicyOf, crewsUsingPolicy, namedPolicyExists } from './scheduling-policy-view.js';
import type { Crew } from '#lib/types/kubemoot.js';

const crew = (name: string, ns: string, spec: object = {}, conditions: object[] = []) =>
	({ apiVersion: 'kubemoot.ai/v1alpha1', kind: 'Crew', metadata: { name, namespace: ns }, spec, status: { conditions } }) as unknown as Crew;
const cond = (status: string, reason: string, message: string) => ({ type: 'SchedulingPolicyResolved', status, reason, message });

describe('the scheduling policy of a Crew', () => {
	it('reads the policy it names and what the operator said about it', () => {
		const p = crewSchedulingPolicyOf(crew('a', 'ns', { schedulingPolicyRef: 'shared' }, [cond('True', 'NamedPolicy', 'CrewSchedulingPolicy "shared" applies')]));
		expect(p).toEqual({ named: 'shared', reason: 'NamedPolicy', message: 'CrewSchedulingPolicy "shared" applies', status: 'True' });
		expect(namedPolicyExists(p)).toBe(true);
	});

	it('reads a crew that names none, resolved to its archetype default', () => {
		const p = crewSchedulingPolicyOf(crew('a', 'ns', {}, [cond('True', 'ArchetypeDefault', 'the panel default applies')]));
		expect(p.named).toBeNull();
		expect(p.reason).toBe('ArchetypeDefault');
		expect(namedPolicyExists(p)).toBe(false);
	});

	it('does not link a named policy the operator did not find', () => {
		const p = crewSchedulingPolicyOf(crew('a', 'ns', { schedulingPolicyRef: 'gone' }, [cond('False', 'PolicyNotFound', 'not in the namespace')]));
		expect(p.status).toBe('False');
		expect(namedPolicyExists(p)).toBe(false);
	});

	it('reads a crew the operator has not reached', () => {
		expect(crewSchedulingPolicyOf(crew('a', 'ns'))).toEqual({ named: null, reason: null, message: null, status: null });
	});
});

describe('the crews that use a policy', () => {
	const crews = [
		crew('beta', 'ns', { schedulingPolicyRef: 'shared' }),
		crew('alpha', 'ns', { schedulingPolicyRef: 'shared' }),
		crew('gamma', 'ns', { schedulingPolicyRef: 'own' }),
		crew('delta', 'ns'),
		crew('alpha', 'other', { schedulingPolicyRef: 'shared' })
	];
	it('lists, sorted, the crews of the policy namespace that name it and no others', () => {
		expect(crewsUsingPolicy('shared', 'ns', crews)).toEqual(['ns/alpha', 'ns/beta']);
		expect(crewsUsingPolicy('unused', 'ns', crews)).toEqual([]);
	});
});
