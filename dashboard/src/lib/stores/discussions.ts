import { writable, derived } from 'svelte/store';
import { browser } from '$app/env';
import { resolve } from '$app/paths';
import { trackWatch } from './connection.js';
import { compareCodeUnits } from '#lib/text-utils.js';
import type { DiscussionMessage } from '#lib/types/kubemoot.js';
import {
	DISCUSS_ALL,
	parseDiscussSubject,
	tryCrewScope,
	type CrewScope,
	type DiscussSubject
} from '#lib/crewScope.js';

export interface Thread {
	threadId: string;
	channel: string;
	userQuery: string;
	startedBy: string;
	startedAt: string;
	messages: DiscussionMessage[];
	status: 'open' | 'synthesized' | 'closed';
	agreeCount: number;
	concernCount: number;
	blockCount: number;
	standAsideCount: number;
	advisoryCount: number;
	proposalCount: number;
	// Namespace and crew come from the message subject
	// (kubemoot.discuss.<ns>.<crew>.<channel>.<thread>); crew falls back to the
	// message metadata when the subject is unknown.
	namespace?: string;
	crew?: string;
	crewVersion?: string;
	// Legacy aliases
	contributorCount: number;
	declineCount: number;
}

// Module-level state - survives navigation
const threadsMap = writable<Map<string, Thread>>(new Map());
export const connected = writable(false);
export const streamReady = writable(false);

let eventSource: EventSource | undefined;
let initialized = false;

const reopen = (t: Thread) => {
	t.status = 'open';
};
const countAgree = (t: Thread) => {
	t.agreeCount++;
	t.contributorCount++;
};
const countStandAside = (t: Thread) => {
	t.standAsideCount++;
	t.declineCount++;
};

// How each message type moves a thread's tallies and status. 'contribution' and
// 'decline' are legacy aliases for 'agree' and 'stand_aside'.
const THREAD_COUNT_UPDATES = new Map<string, (t: Thread, msg: DiscussionMessage) => void>(
	Object.entries({
		agree: countAgree,
		contribution: countAgree,
		concern: (t) => t.concernCount++,
		block: (t) => t.blockCount++,
		stand_aside: countStandAside,
		decline: countStandAside,
		advisory: (t) => t.advisoryCount++,
		proposal: (t) => t.proposalCount++,
		synthesis: (t, msg) => {
			// The text of a turn the person stopped is not an answer.
			t.status = msg.metadata?.outcome === 'stopped' ? 'closed' : 'synthesized';
		},
		follow_up: reopen,
		reply: reopen,
		thread_close: (t: Thread) => {
			t.status = 'closed';
		}
	})
);

function updateThreadCounts(thread: Thread, msg: DiscussionMessage) {
	THREAD_COUNT_UPDATES.get(msg.messageType)?.(thread, msg);
}

function emptyThreadCounts() {
	return {
		agreeCount: 0,
		concernCount: 0,
		blockCount: 0,
		standAsideCount: 0,
		advisoryCount: 0,
		proposalCount: 0,
		contributorCount: 0,
		declineCount: 0
	};
}

/** The namespace+crew a thread belongs to, or null when either is unknown. */
export function threadScope(thread: Pick<Thread, 'namespace' | 'crew'>): CrewScope | null {
	return tryCrewScope(thread.namespace, thread.crew);
}

function scopeFields(msg: DiscussionMessage, subject: DiscussSubject | null) {
	return {
		namespace: subject?.namespace,
		crew: msg.metadata?.crew ?? subject?.crew
	};
}

// Fills a thread's namespace and crew from a later message when the thread was
// created from one that did not carry them.
function fillScope(thread: Thread, subject: DiscussSubject | null) {
	if (!subject) return;
	thread.namespace ??= subject.namespace;
	thread.crew ??= subject.crew;
}

/** A new thread opened by its thread_start message. */
function threadFromStart(msg: DiscussionMessage, subject: DiscussSubject | null): Thread {
	return {
		threadId: msg.threadId,
		channel: msg.channel ?? '',
		...scopeFields(msg, subject),
		crewVersion: msg.metadata?.crewVersion,
		userQuery: msg.metadata?.userQuery || msg.content || '',
		startedBy: msg.agentName,
		startedAt: msg.timestamp ?? '',
		messages: [msg],
		status: 'open',
		...emptyThreadCounts()
	};
}

function applyThreadStart(
	threads: Map<string, Thread>,
	existing: Thread | undefined,
	msg: DiscussionMessage,
	subject: DiscussSubject | null
) {
	if (!existing) {
		threads.set(msg.threadId, threadFromStart(msg, subject));
		return;
	}
	// With ordered stream delivery this path rarely fires,
	// but kept for robustness (e.g., broadcast duplicates)
	const query = msg.metadata?.userQuery || msg.content;
	if (query && !existing.userQuery) {
		existing.userQuery = query;
		existing.startedBy = msg.agentName;
		existing.startedAt = msg.timestamp ?? '';
		existing.channel = msg.channel ?? '';
	}
	if (!existing.messages.some((m) => m.messageType === 'thread_start')) {
		existing.messages.unshift(msg);
	}
	fillScope(existing, subject);
	threads.set(msg.threadId, { ...existing });
}

function applyUnknownThreadMessage(
	threads: Map<string, Thread>,
	msg: DiscussionMessage,
	subject: DiscussSubject | null
) {
	const thread: Thread = {
		threadId: msg.threadId,
		channel: msg.channel && msg.channel !== 'broadcast' ? msg.channel : 'general',
		userQuery: msg.content || '',
		startedBy: msg.agentName,
		startedAt: msg.timestamp ?? '',
		...scopeFields(msg, subject),
		crewVersion: msg.metadata?.crewVersion,
		messages: [msg],
		status: 'open',
		...emptyThreadCounts()
	};
	updateThreadCounts(thread, msg);
	threads.set(msg.threadId, thread);
}

/**
 * Folds one discussion message into the thread map, in place. `subject` is the NATS
 * subject the message arrived on; its namespace and crew scope the thread. Returns
 * false when the message was already there.
 */
function foldMessage(threads: Map<string, Thread>, msg: DiscussionMessage, subject?: string): boolean {
	const parsed = parseDiscussSubject(subject);
	const existing = threads.get(msg.threadId);

	// Dedup by messageId
	if (existing && msg.messageId && existing.messages.some((m) => m.messageId === msg.messageId)) {
		return false;
	}

	if (msg.messageType === 'thread_start') {
		applyThreadStart(threads, existing, msg, parsed);
	} else if (existing) {
		const updated = { ...existing, messages: [...existing.messages, msg] };
		fillScope(updated, parsed);
		updateThreadCounts(updated, msg);
		threads.set(msg.threadId, updated);
	} else {
		// Message arrived for unknown thread (rare with ordered delivery)
		applyUnknownThreadMessage(threads, msg, parsed);
	}
	return true;
}

/** Drops threads from the view, as after the conversation they belong to is deleted. */
export function forgetThreads(threadIds: readonly string[]) {
	threadsMap.update((threads) => {
		let changed = false;
		for (const id of threadIds) changed = threads.delete(id) || changed;
		return changed ? new Map(threads) : threads;
	});
}

/** Folds one live discussion message into the threads and notifies subscribers once. */
export function handleMessage(msg: DiscussionMessage, subject?: string) {
	threadsMap.update((threads) => (foldMessage(threads, msg, subject) ? new Map(threads) : threads));
}

/** One SSE connection to the live feed (/api/nats/subscribe): live messages only. */
function startStream() {
	if (eventSource) return;

	// The live feed of every namespace's discussion subjects, read as the cluster account's
	// observer: it has no replay (a consumer needs JetStream, which the observer does not hold),
	// so messages published while the page was closed are not shown here.
	const streamUrl = `${resolve('/api/nats/subscribe')}?subject=${encodeURIComponent(DISCUSS_ALL)}`;
	eventSource = new EventSource(streamUrl);
	trackWatch(eventSource, resolve('/api/nats/subscribe'));

	eventSource.onopen = () => {
		connected.set(true);
	};

	eventSource.onmessage = (event) => {
		try {
			const envelope = JSON.parse(event.data);

			if (envelope.type === 'connected') {
				streamReady.set(true);
				return;
			}

			if (envelope.type !== 'message' || !envelope.data) return;

			const data = typeof envelope.data === 'string' ? JSON.parse(envelope.data) : envelope.data;
			if (!data.threadId || !data.messageType) return;
			handleMessage(data as DiscussionMessage, envelope.subject);
		} catch {
			// Ignore parse errors
		}
	};

	eventSource.onerror = () => {
		connected.set(false);
		// EventSource auto-reconnects to the live feed
	};
}

/** Call from onMount: opens the live feed. No-op if already initialized. */
export function initDiscussions() {
	if (!browser || initialized) return;
	initialized = true;
	startStream();
}

export const threads = {
	subscribe: threadsMap.subscribe
};

/** The time of a thread's newest message, or of its start; 0 when nothing carries a usable time. */
export function threadActivity(thread: Pick<Thread, 'messages' | 'startedAt'>): number {
	let latest = 0;
	for (const m of thread.messages) latest = Math.max(latest, timeOf(m.timestamp));
	return Math.max(latest, timeOf(thread.startedAt));
}

/** When a thread started: its own start time, else its earliest message; '' when none has a time. */
export function threadStartedAt(thread: Pick<Thread, 'messages' | 'startedAt'>): string {
	if (timeOf(thread.startedAt) > 0) return thread.startedAt;
	const times = thread.messages.flatMap((m) => (m.timestamp && timeOf(m.timestamp) > 0 ? [m.timestamp] : []));
	const earliest = times.toSorted((a, b) => timeOf(a) - timeOf(b));
	return earliest[0] ?? '';
}

function timeOf(iso: string | undefined): number {
	const t = Date.parse(iso ?? '');
	return Number.isNaN(t) ? 0 : t;
}

/** Newest activity first; threads with equal times keep one fixed order, so a reload lists them alike. */
export function byLatestActivity(a: Thread, b: Thread): number {
	return threadActivity(b) - threadActivity(a) || compareCodeUnits(a.threadId, b.threadId);
}

export const sortedThreads = derived(threadsMap, ($threads) => Array.from($threads.values()).sort(byLatestActivity));
