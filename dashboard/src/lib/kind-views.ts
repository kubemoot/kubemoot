// What the read-only page of each declared kind shows: its state as a badge, the facts a list card
// carries, and the facts of the detail's Spec and Status. The pages and cards read these, so a card and
// its page always agree. A kind with a richer page (the archetypes) has its own components and still lists
// itself here, so the list and the navigation treat every kind alike.

import type { BadgeStatus } from '#lib/status.js';
import { NO_VALUE, yesNo } from '#lib/resource-status.js';
import type { Condition, DeclaredObject } from '#lib/types/kubemoot.js';

/** One labelled value. A null value shows as "no value". */
export interface Fact {
	label: string;
	value: string | number | null;
	mono?: boolean;
}

export interface KindState {
	status: BadgeStatus;
	label: string;
}

/** Words for a badge that has no state to show: what is not reported, so a person knows what to look for. */
function notReported(what: string): string {
	return `${what} not reported`;
}

/** Text a kind keeps for agents (a skill's content), shown rendered under its own heading. */
export interface KindText {
	title: string;
	markdown: string;
}

export interface KindView {
	/** The kind as it is written in prose on the page ("Skill"). */
	label: string;
	state(r: DeclaredObject): KindState;
	/** The facts a list card carries. */
	card(r: DeclaredObject): Fact[];
	spec(r: DeclaredObject): Fact[];
	status(r: DeclaredObject): Fact[];
	text?(r: DeclaredObject): KindText | null;
}

type Bag = Record<string, unknown>;

function bag(value: unknown): Bag {
	return typeof value === 'object' && value !== null && !Array.isArray(value) ? (value as Bag) : {};
}

function str(value: unknown): string | null {
	if (typeof value === 'string') return value === '' ? null : value;
	if (typeof value === 'number' || typeof value === 'boolean') return String(value);
	return null;
}

function names(value: unknown): string | null {
	if (!Array.isArray(value) || value.length === 0) return null;
	const out = value.map((v) => (typeof v === 'string' ? v : str(bag(v).name))).filter((v): v is string => v !== null);
	return out.length === 0 ? null : out.join(', ');
}

function count(value: unknown): number {
	return Array.isArray(value) ? value.length : 0;
}

/** The state a list of conditions gives: any False is an error, all True is ready, none recorded is unknown. */
export function conditionState(conditions: readonly Condition[] | undefined, ready = 'Ready', what = 'Readiness'): KindState {
	if (!conditions || conditions.length === 0) return { status: 'unknown', label: notReported(what) };
	if (conditions.some((c) => c.status === 'False')) return { status: 'error', label: 'Not ready' };
	return conditions.every((c) => c.status === 'True') ? { status: 'success', label: ready } : { status: 'pending', label: 'Pending' };
}

/**
 * Why an object is not in a good state, in the operator's words: the message of the first condition that is
 * False, else the status message, the validation error or the last error. Null when it says nothing.
 */
export function reasonOf(r: DeclaredObject): string | null {
	const failed = (r.status?.conditions ?? []).find((c) => c.status === 'False' && c.message);
	return failed?.message ?? str(r.status?.message) ?? str(r.status?.validationError) ?? str(r.status?.lastError);
}

/** The reason to show beside a badge: only a badge that is not good or unknown has one. */
export function badgeReason(view: KindView, r: DeclaredObject): string | null {
	const { status } = view.state(r);
	return status === 'error' || status === 'pending' ? reasonOf(r) : null;
}

/** Ready when status.ready, else the conditions say. */
function readyState(r: DeclaredObject): KindState {
	if (r.status?.ready === true) return { status: 'success', label: 'Ready' };
	if (r.status?.ready === false && !r.status?.conditions?.length) return { status: 'pending', label: 'Not ready' };
	return conditionState(r.status?.conditions);
}

/** A URL without its query or credentials: a webhook address often carries a token there. */
export function plainUrl(raw: string | null): string | null {
	if (raw === null) return null;
	try {
		const u = new URL(raw);
		return `${u.protocol}//${u.host}${u.pathname}`;
	} catch {
		return raw.split('?')[0];
	}
}

const PHASE_STATUS: Record<string, BadgeStatus> = {
	Ready: 'success',
	Approved: 'success',
	Promoted: 'success',
	Retired: 'unknown',
	Refused: 'error',
	Failed: 'error',
	Active: 'success',
	Expired: 'unknown'
};

/** A phase word as a badge: the settled good ones success, the failures error, final and idle ones unknown, the rest pending. */
export function phaseState(phase: string | undefined): KindState {
	if (!phase) return { status: 'unknown', label: notReported('Phase') };
	return { status: PHASE_STATUS[phase] ?? 'pending', label: phase };
}

const skill: KindView = {
	label: 'Skill',
	state: readyState,
	card: (r) => [
		{ label: 'Description', value: str(r.spec?.description) },
		{ label: 'Tools', value: names(r.spec?.mcpServers) },
		{ label: 'Sources', value: names(r.spec?.ragSources) }
	],
	spec: (r) => [
		{ label: 'Description', value: str(r.spec?.description) },
		{ label: 'Order', value: str(r.spec?.order) },
		{ label: 'MCP servers', value: names(r.spec?.mcpServers) },
		{ label: 'RAG sources', value: names(r.spec?.ragSources) }
	],
	status: (r) => [{ label: 'Observed generation', value: str(r.status?.observedGeneration) }],
	text: (r) => {
		const content = str(r.spec?.content);
		return content === null ? null : { title: 'Content', markdown: content };
	}
};

function lastFired(r: DeclaredObject): string | null {
	const at = str(r.status?.lastFiredAt);
	const agent = str(r.status?.lastFiredAgent);
	if (at === null) return null;
	return agent ? `${at} by ${agent}` : at;
}

const notificationSink: KindView = {
	label: 'Notification sink',
	state: (r) => (r.status?.ready === true ? { status: 'success', label: 'Ready' } : { status: 'pending', label: 'Not ready' }),
	card: (r) => [
		{ label: 'Webhook', value: plainUrl(str(bag(r.spec?.webhook).url)), mono: true },
		{ label: 'Channels', value: names(r.spec?.channels) },
		{ label: 'Agents', value: names(r.spec?.agents) }
	],
	spec: (r) => {
		const webhook = bag(r.spec?.webhook);
		return [
			{ label: 'Webhook', value: plainUrl(str(webhook.url)), mono: true },
			{ label: 'Method', value: str(webhook.method) },
			{ label: 'Header names', value: names(webhook.headers) },
			{ label: 'Channels', value: names(r.spec?.channels) },
			{ label: 'Agents', value: names(r.spec?.agents) },
			{ label: 'Title', value: str(r.spec?.title) },
			{ label: 'Priority', value: str(r.spec?.priority) }
		];
	},
	status: (r) => [
		{ label: 'Ready', value: yesNo(r.status?.ready === true) },
		{ label: 'Last fired', value: lastFired(r) },
		{ label: 'Dispatched', value: str(r.status?.totalDispatched) },
		{ label: 'Failed', value: str(r.status?.totalFailed) },
		{ label: 'Last error', value: str(r.status?.lastError) }
	]
};

const rerankModel: KindView = {
	label: 'Rerank model',
	state: readyState,
	card: (r) => [
		{ label: 'Model', value: str(r.spec?.model), mono: true },
		{ label: 'Server', value: str(r.status?.boundServer) ?? str(r.spec?.serverRef) },
		{ label: 'Protocol', value: str(r.status?.protocol) ?? str(r.spec?.protocol) }
	],
	spec: (r) => [
		{ label: 'Model', value: str(r.spec?.model), mono: true },
		{ label: 'Server ref', value: str(r.spec?.serverRef) },
		{ label: 'Protocol', value: str(r.spec?.protocol) }
	],
	status: (r) => [
		{ label: 'State', value: str(r.status?.state) },
		{ label: 'Bound server', value: str(r.status?.boundServer) },
		{ label: 'Endpoint', value: str(r.status?.endpoint), mono: true },
		{ label: 'Protocol', value: str(r.status?.protocol) },
		{ label: 'Message', value: str(r.status?.message) }
	]
};

const busAccess: KindView = {
	label: 'Bus access',
	state: (r) => phaseState(str(r.status?.phase) ?? undefined),
	card: (r) => [
		{ label: 'Namespace', value: str(r.spec?.namespace), mono: true },
		{ label: 'Access', value: r.spec?.write === true ? 'Read and write' : 'Read' },
		{ label: 'Expires', value: str(r.status?.expiresAt) }
	],
	spec: (r) => [
		{ label: 'Namespace', value: str(r.spec?.namespace), mono: true },
		{ label: 'Access', value: r.spec?.write === true ? 'Read and write' : 'Read' },
		{ label: 'Reason', value: str(r.spec?.reason) },
		{ label: 'Duration', value: str(r.spec?.duration) }
	],
	status: (r) => [
		{ label: 'Phase', value: str(r.status?.phase) },
		{ label: 'Expires', value: str(r.status?.expiresAt) },
		{ label: 'Credentials Secret', value: [str(r.status?.secretNamespace), str(r.status?.secretName)].filter(Boolean).join('/') || null, mono: true },
		{ label: 'Message', value: str(r.status?.message) }
	]
};

const schedulingPolicy: KindView = {
	label: 'Scheduling policy',
	state: (r) => (str(r.status?.validationError) ? { status: 'error', label: 'Invalid' } : conditionState(r.status?.conditions, 'Valid', 'Validity')),
	card: (r) => [
		{ label: 'Crew', value: str(r.spec?.crewRef) },
		{ label: 'Rules', value: count(r.spec?.rules) },
		{ label: 'Placement', value: str(r.spec?.placementPolicy) }
	],
	spec: (r) => [
		{ label: 'Crew', value: str(r.spec?.crewRef) },
		{ label: 'Phases with rules', value: names((Array.isArray(r.spec?.rules) ? r.spec.rules : []).map((rule) => str(bag(rule).phase))) },
		{ label: 'Rules', value: count(r.spec?.rules) },
		{ label: 'Placement policy', value: str(r.spec?.placementPolicy) },
		{ label: 'Topology key', value: str(bag(r.spec?.topologySpread).topologyKey), mono: true }
	],
	status: (r) => [
		{ label: 'Last validated', value: str(r.status?.lastValidated) },
		{ label: 'Validation error', value: str(r.status?.validationError) },
		{ label: 'Phases reported', value: count(r.status?.phaseStatus) }
	]
};

/** What `conversationEnded` means, in words. */
export function conversationEndedText(ended: boolean | undefined): string {
	return ended ? 'Yes: the conversation that asked has ended, so the recruits are retired' : 'No';
}

const recruitmentView: KindView = {
	label: 'Recruitment',
	state: (r) => phaseState(str(bag(r.status).phase) ?? undefined),
	card: (r) => {
		const spec = bag(r.spec);
		const status = bag(r.status);
		return [
			{ label: 'Phase', value: str(status.phase) },
			{ label: 'Reason', value: str(status.reason) },
			{ label: 'Crew', value: str(spec.crew) },
			{ label: 'Scope', value: str(spec.scope) },
			{ label: 'Conversation ended', value: yesNo(status.conversationEnded === true) }
		];
	},
	spec: (r) => {
		const spec = bag(r.spec);
		return [
			{ label: 'Moot', value: str(spec.moot) },
			{ label: 'Asking crew', value: str(spec.crew) },
			{ label: 'Scope', value: str(spec.scope) },
			{ label: 'Purpose', value: str(spec.purpose) },
			{ label: 'Templates', value: names(spec.templates) },
			{ label: 'Thread', value: str(spec.threadId), mono: true },
			{ label: 'Conversation', value: str(spec.conversationId), mono: true },
			{ label: 'Request', value: str(spec.requestId), mono: true }
		];
	},
	status: (r) => {
		const status = bag(r.status);
		return [
			{ label: 'Phase', value: str(status.phase) },
			{ label: 'Reason', value: str(status.reason) },
			{ label: 'Message', value: str(status.message) },
			{ label: 'Recruited agents', value: names(status.agents) },
			{ label: 'Recruited crew', value: str(status.crew) },
			{ label: 'Approval mode', value: str(bag(status.approval).mode) },
			{ label: 'Decision', value: str(bag(status.decision).outcome) },
			{ label: 'Conversation ended', value: conversationEndedText(status.conversationEnded === true) }
		];
	}
};

const NONE = (): Fact[] => [];

/** An archetype is valid or it is not; its page has its own sections, so only the list reads these. */
function archetypeState(r: DeclaredObject): KindState {
	if (r.status?.valid === true) return { status: 'success', label: 'Valid' };
	return r.status?.valid === false ? { status: 'error', label: 'Invalid' } : { status: 'unknown', label: notReported('Validity') };
}

const crewArchetype: KindView = {
	label: 'Crew archetype',
	state: archetypeState,
	card: (r) => [
		{ label: 'Description', value: str(r.spec?.description) },
		{ label: 'Roles', value: names(r.spec?.roles) },
		{ label: 'Phases', value: count(r.spec?.phases) },
		{ label: 'Signals', value: count(r.spec?.signals) }
	],
	spec: NONE,
	status: NONE
};

/** What a request to the Moot may be for, in words: the archetype's recruit scope. */
export function recruitScopeText(scope: string | null): string {
	if (scope === 'crew') return 'sub-crews';
	if (scope === 'both') return 'agents or sub-crews';
	return 'agents';
}

const mootArchetype: KindView = {
	label: 'Moot archetype',
	state: archetypeState,
	card: (r) => {
		const recruit = bag(r.spec?.recruit);
		return [
			{ label: 'Description', value: str(r.spec?.description) },
			{ label: 'Crews may recruit', value: recruitScopeText(str(recruit.scope)) },
			{ label: 'Recruits per thread (max)', value: str(recruit.maxPerDiscussion) ?? '1' },
			{ label: 'Behavior files', value: count(r.status?.files) },
			{ label: 'Validity', value: str(r.status?.message) }
		];
	},
	spec: NONE,
	status: NONE
};

/** The kinds a page lists. The archetypes have their own detail components; the rest use the generic one. */
export const KIND_VIEWS = {
	skills: skill,
	notificationsinks: notificationSink,
	rerankmodels: rerankModel,
	busaccesses: busAccess,
	crewschedulingpolicies: schedulingPolicy,
	recruitments: recruitmentView,
	crewarchetypes: crewArchetype,
	mootarchetypes: mootArchetype
} satisfies Record<string, KindView>;

/** The plural of a kind that has a view. */
export type KindPlural = keyof typeof KIND_VIEWS;

/** A fact's value as text, with the mark for no value. */
export function factText(fact: Fact): string {
	return fact.value === null || fact.value === '' ? NO_VALUE : String(fact.value);
}
