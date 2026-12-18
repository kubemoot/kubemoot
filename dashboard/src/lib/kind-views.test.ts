import { describe, expect, it } from 'vitest';
import type { DeclaredObject } from '#lib/types/kubemoot.js';
import { NO_VALUE } from '#lib/resource-status.js';
import { recruitScopeText, reasonOf, badgeReason, conditionState, conversationEndedText, factText, KIND_VIEWS, phaseState, plainUrl } from './kind-views.js';

const obj = (spec: Record<string, unknown> = {}, status: DeclaredObject['status'] = {}): DeclaredObject => ({
	apiVersion: 'kubemoot.ai/v1alpha1',
	kind: 'X',
	metadata: { name: 'demo', namespace: 'kubemoot' },
	spec,
	status
});
const cond = (type: string, status: 'True' | 'False' | 'Unknown', message = '') => ({ type, status, reason: '', message, lastTransitionTime: '' });
const labelled = (facts: { label: string; value: unknown }[]) => Object.fromEntries(facts.map((f) => [f.label, f.value]));

describe('conditionState', () => {
	it('is unknown with no conditions, an error with a False one, ready when all are True, pending otherwise', () => {
		expect(conditionState(undefined).status).toBe('unknown');
		expect(conditionState([]).status).toBe('unknown');
		expect(conditionState([cond('A', 'True'), cond('B', 'False')]).status).toBe('error');
		expect(conditionState([cond('A', 'True')])).toEqual({ status: 'success', label: 'Ready' });
		expect(conditionState([cond('A', 'True')], 'Valid').label).toBe('Valid');
		expect(conditionState([cond('A', 'Unknown')]).status).toBe('pending');
	});
});

describe('phaseState', () => {
	it.each([
		['Ready', 'success'],
		['Approved', 'success'],
		['Failed', 'error'],
		['Refused', 'error'],
		['Retired', 'unknown'],
		['Seating', 'pending'],
		['SomethingNew', 'pending']
	])('shows %s as %s', (phase, status) => {
		expect(phaseState(phase).status).toBe(status);
		expect(phaseState(phase).label).toBe(phase);
	});

	it('is unknown with no phase', () => {
		expect(phaseState(undefined)).toEqual({ status: 'unknown', label: 'Phase not reported' });
	});
});

describe('plainUrl', () => {
	it('drops the query and the fragment, which a webhook often carries a token in', () => {
		expect(plainUrl('https://hooks.example.com/services/abc?token=secret#x')).toBe('https://hooks.example.com/services/abc');
	});

	it('drops credentials in the address', () => {
		expect(plainUrl('https://user:pass@hooks.example.com/x')).toBe('https://hooks.example.com/x');
	});

	it('cuts a value that is not a URL at its query, and passes null', () => {
		expect(plainUrl('not a url?token=1')).toBe('not a url');
		expect(plainUrl(null)).toBeNull();
	});
});

describe('factText', () => {
	it('marks no value', () => {
		expect(factText({ label: 'a', value: null })).toBe(NO_VALUE);
		expect(factText({ label: 'a', value: '' })).toBe(NO_VALUE);
		expect(factText({ label: 'a', value: 0 })).toBe('0');
	});
});

describe('the Skill view', () => {
	const view = KIND_VIEWS.skills;
	const skill = obj({ description: 'Reads nodes', order: 3, mcpServers: [{ name: 'k8s' }], ragSources: [{ name: 'docs' }], content: '# Steps\n\nDo it.' }, { conditions: [cond('Ready', 'True')] });

	it('shows the description, tools and sources on the card', () => {
		expect(labelled(view.card(skill))).toEqual({ Description: 'Reads nodes', Tools: 'k8s', Sources: 'docs' });
	});

	it('gives its content as markdown, and none when there is none', () => {
		expect(view.text?.(skill)).toEqual({ title: 'Content', markdown: '# Steps\n\nDo it.' });
		expect(view.text?.(obj({}))).toBeNull();
	});

	it('reads its state from its conditions', () => {
		expect(view.state(skill).status).toBe('success');
		expect(view.state(obj()).status).toBe('unknown');
	});

	it('reads a spec of the wrong shape as empty', () => {
		const odd = obj({ mcpServers: 'k8s', ragSources: [5, null], order: { x: 1 } });
		expect(labelled(view.spec(odd))).toMatchObject({ 'MCP servers': null, 'RAG sources': null, Order: null });
	});
});

describe('the NotificationSink view', () => {
	const view = KIND_VIEWS.notificationsinks;
	const sink = obj(
		{ webhook: { url: 'https://hooks.example.com/x?key=k', method: 'POST', headers: [{ name: 'Authorization', value: 'Bearer secret' }] }, channels: ['alerts'], agents: ['a'] },
		{ ready: true, lastFiredAt: '2026-12-17T10:00:00Z', lastFiredAgent: 'a', totalDispatched: 4, totalFailed: 1, lastError: 'boom' }
	);

	it('shows the webhook without its query and the header names without their values', () => {
		const spec = labelled(view.spec(sink));
		expect(spec.Webhook).toBe('https://hooks.example.com/x');
		expect(spec['Header names']).toBe('Authorization');
		expect(JSON.stringify(view.spec(sink))).not.toContain('secret');
		expect(JSON.stringify(view.card(sink))).not.toContain('key=k');
	});

	it('reports delivery counts', () => {
		expect(labelled(view.status(sink))).toMatchObject({ Ready: 'Yes', 'Last fired': '2026-12-17T10:00:00Z by a', Dispatched: '4', Failed: '1', 'Last error': 'boom' });
		expect(view.state(sink).status).toBe('success');
		expect(view.state(obj({}, {})).status).toBe('pending');
	});

	it('handles a sink with no webhook', () => {
		expect(labelled(view.card(obj({}))).Webhook).toBeNull();
	});
});

describe('the RerankModel view', () => {
	it('shows the model, the bound server and the protocol', () => {
		const view = KIND_VIEWS.rerankmodels;
		const m = obj({ model: 'bge-reranker', serverRef: 'vllm-a', protocol: 'cohere' }, { ready: true, boundServer: 'vllm-b', endpoint: 'https://x' });
		expect(labelled(view.card(m))).toEqual({ Model: 'bge-reranker', Server: 'vllm-b', Protocol: 'cohere' });
		expect(view.state(m).status).toBe('success');
		expect(view.state(obj({}, { ready: false })).label).toBe('Not ready');
	});
});

describe('the BusAccess view', () => {
	const view = KIND_VIEWS.busaccesses;
	it('says what access was granted, why and when it ends, and names the credentials Secret only', () => {
		const b = obj({ namespace: 'pilot', reason: 'debugging', duration: '1h', write: true }, { phase: 'Active', expiresAt: '2026-12-18T00:00:00Z', secretName: 's', secretNamespace: 'pilot' });
		expect(labelled(view.spec(b))).toMatchObject({ Namespace: 'pilot', Access: 'Read and write', Reason: 'debugging', Duration: '1h' });
		expect(labelled(view.status(b))['Credentials Secret']).toBe('pilot/s');
		expect(view.state(b).status).toBe('success');
		expect(labelled(view.card(obj({ namespace: 'x' }))).Access).toBe('Read');
	});

	it('shows no Secret when none is named', () => {
		expect(labelled(view.status(obj({}, {})))['Credentials Secret']).toBeNull();
	});
});

describe('the CrewSchedulingPolicy view', () => {
	const view = KIND_VIEWS.crewschedulingpolicies;
	it('lists the phases that have rules and says the policy is invalid when the operator found it so', () => {
		const p = obj({ rules: [{ phase: 'evaluating' }, { phase: 'synthesis' }], placementPolicy: 'spread' }, { lastValidated: 't' });
		expect(labelled(view.spec(p))).toMatchObject({ 'Phases with rules': 'evaluating, synthesis', Rules: 2 });
		expect(view.state(obj({}, { validationError: 'bad phase' })).label).toBe('Invalid');
		expect(view.state(obj({}, { conditions: [cond('Valid', 'True')] })).label).toBe('Valid');
	});

	it('names no crew: a Crew names its policy, not the other way round', () => {
		const p = obj({ crewRef: 'old', rules: [{ phase: 'synthesis' }] });
		expect(Object.keys(labelled(view.spec(p)))).not.toContain('Crew');
		expect(Object.keys(labelled(view.card(p)))).not.toContain('Crew');
	});

	it('reads a policy with no rules', () => {
		expect(labelled(view.spec(obj({})))['Phases with rules']).toBeNull();
	});
});

describe('the Recruitment view', () => {
	const view = KIND_VIEWS.recruitments;
	const r = obj({ moot: 'pilot', crew: 'main', scope: 'agent', purpose: 'a second opinion', threadId: 't1' }, { phase: 'Retired', conversationEnded: true, agents: ['helper'], approval: { mode: 'auto' }, decision: { outcome: 'approve' } });

	it('shows conversationEnded on the card and in the status in words', () => {
		expect(labelled(view.card(r))['Conversation ended']).toBe('Yes');
		expect(labelled(view.status(r))['Conversation ended']).toContain('recruits are retired');
		expect(labelled(view.status(r))).toMatchObject({ Phase: 'Retired', 'Recruited agents': 'helper', 'Approval mode': 'auto', Decision: 'approve' });
	});

	it('says No when the conversation has not ended', () => {
		expect(labelled(view.card(obj({}, { phase: 'Ready' })))['Conversation ended']).toBe('No');
		expect(conversationEndedText(undefined)).toBe('No');
	});

	it('shows the request', () => {
		expect(labelled(view.spec(r))).toMatchObject({ Moot: 'pilot', 'Asking crew': 'main', Scope: 'agent', Purpose: 'a second opinion', Thread: 't1' });
	});
});

describe('the archetype list views', () => {
	it('say valid, invalid or not reported, and count what the crew archetype declares', () => {
		const crew = KIND_VIEWS.crewarchetypes;
		expect(crew.state(obj({}, { valid: true })).label).toBe('Valid');
		expect(crew.state(obj({}, { valid: false })).status).toBe('error');
		expect(crew.state(obj()).status).toBe('unknown');
		expect(labelled(crew.card(obj({ roles: [{}, {}], phases: [{}], signals: [] })))).toMatchObject({ Phases: 1, Signals: 0 });
		expect(crew.state(obj()).label).toBe('Validity not reported');
		expect(labelled(crew.card(obj({ roles: [{ name: 'coordinator' }, { name: 'tooler' }] })))).toMatchObject({ Roles: 'coordinator, tooler' });
	});

	it('shows what crews may recruit, how many per thread, the behavior files and the validity message', () => {
		const moot = KIND_VIEWS.mootarchetypes;
		const card = labelled(moot.card(obj({ recruit: { scope: 'both', maxPerDiscussion: 2 } }, { files: ['a.md', 'b.md'], message: 'archetype "commons" has 2 files' })));
		expect(card).toMatchObject({ 'Crews may recruit': 'agents or sub-crews', 'Recruits per thread (max)': '2', 'Behavior files': 2, Validity: 'archetype "commons" has 2 files' });
		expect(labelled(moot.card(obj({})))).toMatchObject({ 'Crews may recruit': 'agents', 'Recruits per thread (max)': '1', 'Behavior files': 0 });
		expect(recruitScopeText('crew')).toBe('sub-crews');
	});

});

describe('reasonOf and badgeReason', () => {
	it('gives the message of the first False condition, else the status message, validation error or last error', () => {
		expect(reasonOf(obj({}, { conditions: [cond('Ready', 'True', 'fine'), cond('Valid', 'False', 'bad rule')], message: 'other' }))).toBe('bad rule');
		expect(reasonOf(obj({}, { message: 'waiting' }))).toBe('waiting');
		expect(reasonOf(obj({}, { validationError: 'no crew' }))).toBe('no crew');
		expect(reasonOf(obj({}, { lastError: 'timeout' }))).toBe('timeout');
		expect(reasonOf(obj())).toBeNull();
	});

	it('shows a reason only beside a badge that is not good', () => {
		const sched = KIND_VIEWS.crewschedulingpolicies;
		expect(badgeReason(sched, obj({}, { validationError: 'no crew' }))).toBe('no crew');
		expect(badgeReason(sched, obj({}, { conditions: [cond('Valid', 'True')], message: 'ok' }))).toBeNull();
	});

	it('names what is not reported on a badge with no state', () => {
		expect(KIND_VIEWS.skills.state(obj()).label).toBe('Readiness not reported');
		expect(KIND_VIEWS.crewschedulingpolicies.state(obj()).label).toBe('Validity not reported');
	});
});
