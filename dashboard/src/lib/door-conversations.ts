// A crew's conversations as its door lists them, and the turns of one as the door reads them. The
// dashboard's own bus credential sees only the live feed, so a conversation that began before the
// page opened, and its first question, come from the door as the signed-in person (the same
// answers kmctl shows). The list entries and the opened turns are turned into thread-shaped
// stand-ins here, so the Conversations page lists and reads them like any thread; a conversation
// the live feed shows in full is left to the feed.

import { resolve } from '$app/paths';
import { REASON_HEADER } from '#lib/access-reason.js';
import { refusalOf } from '#lib/ask-client.js';
import { threadConversationId } from '#lib/conversation-export.js';
import type { CrewScope } from '#lib/crewScope.js';
import type { Thread } from '#lib/stores/discussions.js';
import type { DiscussionMessage } from '#lib/types/kubemoot.js';

/** One conversation as the door lists it. */
export interface DoorConversation {
	conversationId: string;
	/** The first question; empty when the door holds none. */
	question: string;
	startedAt: string;
	lastTurnAt: string;
	turns: number;
	/** The pseudonymous id of the person who started it; the door names it only in the audited view of every caller. */
	owner?: string;
}

/** One turn of a conversation as the door reads it. */
export interface TurnView {
	threadId?: string;
	question: string;
	state: string;
	startedAt?: string;
	endedAt?: string;
	answer: string;
	stopped: boolean;
}

/** What asking the door for a list can be told to do: every caller's conversations, with the reason the person gave. */
export interface ListOptions {
	reason?: string;
}

const listPath = (s: CrewScope) => resolve('/api/gateway/[namespace]/[crew]/conversations', { namespace: s.namespace, crew: s.crew });
const turnsPath = (s: CrewScope, id: string) =>
	resolve('/api/gateway/[namespace]/[crew]/[conversationId]/turns', { namespace: s.namespace, crew: s.crew, conversationId: id });

function text(value: unknown): string {
	return typeof value === 'string' ? value : '';
}

/** The conversations in a door's list answer; an entry with no id is dropped. */
export function parseDoorList(body: unknown): DoorConversation[] {
	const list = (body as { conversations?: unknown } | null)?.conversations;
	if (!Array.isArray(list)) return [];
	return list.flatMap((item: Record<string, unknown> | null) => {
		const conversationId = text(item?.conversationId);
		if (!conversationId) return [];
		const owner = text(item?.owner);
		return [
			{
				conversationId,
				question: text(item?.question),
				startedAt: text(item?.startedAt),
				lastTurnAt: text(item?.lastTurnAt),
				turns: typeof item?.turns === 'number' ? item.turns : 0,
				...(owner ? { owner } : {})
			}
		];
	});
}

/**
 * The conversations the door lists for the crew: the signed-in person's own, or with a reason
 * every caller's (the door checks the person's right and records the reason). Throws AskRefused
 * with the door's words when it refuses.
 */
export async function listDoorConversations(fetchFn: typeof fetch, scope: CrewScope, options: ListOptions = {}): Promise<DoorConversation[]> {
	const all = options.reason !== undefined;
	const res = await fetchFn(`${listPath(scope)}${all ? '?all=true' : ''}`, all ? { headers: { [REASON_HEADER]: options.reason ?? '' } } : undefined);
	if (!res.ok) throw await refusalOf(res);
	return parseDoorList(await res.json());
}

/** The turns of one conversation, read through the door; null when the door cannot say (the page then goes by what it has). */
export async function fetchTurns(fetchFn: typeof fetch, scope: CrewScope, id: string, reason?: string): Promise<TurnView[] | null> {
	try {
		const res = await fetchFn(turnsPath(scope, id), reason ? { headers: { [REASON_HEADER]: reason } } : undefined);
		if (!res.ok) return null;
		const turns = ((await res.json()) as { turns?: unknown }).turns;
		return Array.isArray(turns) ? (turns as TurnView[]) : null;
	} catch {
		return null;
	}
}

// ---------------------------------------------------------------------------- stand-ins

function message(threadId: string, n: number, agentName: string, messageType: DiscussionMessage['messageType'], timestamp: string, content: string, metadata: Record<string, unknown> = {}): DiscussionMessage {
	return { messageId: `${threadId}:${n}`, threadId, agentName, messageType, channel: 'general', timestamp, content, metadata };
}

function emptyThread(threadId: string, scope: CrewScope, startedAt: string, messages: DiscussionMessage[]): Thread {
	return {
		threadId,
		channel: 'general',
		userQuery: '',
		startedBy: 'human',
		startedAt,
		messages,
		status: 'closed',
		namespace: scope.namespace,
		crew: scope.crew,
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

/** The messages of one turn: the person's question, then the crew's answer when there is one. */
function turnMessages(threadId: string, conversationId: string, crew: string, turn: TurnView, at: string): DiscussionMessage[] {
	const meta = { conversationId, crew, userQuery: turn.question };
	const out = [message(threadId, 0, 'human', 'thread_start', at, turn.question, meta)];
	if (turn.answer) out.push(message(threadId, 1, crew, 'synthesis', turn.endedAt ?? at, turn.answer));
	else if (turn.stopped) out.push(message(threadId, 1, crew, 'synthesis', turn.endedAt ?? at, '', { outcome: 'stopped' }));
	return out;
}

/** The thread ids the live feed shows for a conversation. */
function feedThreadIds(threads: readonly Thread[], conversationId: string): Set<string> {
	return new Set(threads.filter((t) => threadConversationId(t) === conversationId).map((t) => t.threadId));
}

/**
 * The stand-in for a listed conversation the live feed does not show in full. With no turns read
 * it holds the first question and the time of the last turn; with the turns read it holds every
 * turn the feed does not already show. Null when the feed shows the conversation and nothing is missing.
 */
export function standIn(listed: DoorConversation, scope: CrewScope, threads: readonly Thread[], turns?: readonly TurnView[]): Thread | null {
	const id = listed.conversationId;
	const onFeed = feedThreadIds(threads, id);
	const threadId = `listed:${id}`;
	const started = listed.startedAt || listed.lastTurnAt;
	const messages: DiscussionMessage[] = [];
	if (turns && turns.length > 0) {
		turns.forEach((turn, i) => {
			if (turn.threadId && onFeed.has(turn.threadId)) return;
			messages.push(...turnMessages(`${threadId}:${i}`, id, scope.crew, turn, turn.startedAt ?? started));
		});
	} else if (onFeed.size === 0) {
		messages.push(message(threadId, 0, 'human', 'thread_start', started, listed.question, { conversationId: id, crew: scope.crew, userQuery: listed.question }));
	}
	if (messages.length === 0) return null;
	// The close marks the time of the last turn, so the list orders the conversation by its latest activity.
	if (listed.lastTurnAt) messages.push(message(threadId, 99, 'human', 'thread_close', listed.lastTurnAt, ''));
	return emptyThread(threadId, scope, started, messages);
}

/** The threads with a stand-in for each listed conversation of the crew the live feed does not show in full. */
export function withListed(
	threads: readonly Thread[],
	listed: readonly DoorConversation[],
	scope: CrewScope | null,
	turnsOf: ReadonlyMap<string, readonly TurnView[]> = new Map()
): Thread[] {
	if (!scope) return [...threads];
	const extra = listed.flatMap((c) => {
		const found = standIn(c, scope, threads, turnsOf.get(c.conversationId));
		return found ? [found] : [];
	});
	return extra.length === 0 ? [...threads] : [...threads, ...extra];
}

/** A thread the live feed holds without its opening message: it has no question to name it by, so a list leaves it out. */
export function isNameless(thread: Pick<Thread, 'messages'>): boolean {
	return !thread.messages.some((m) => m.messageType === 'thread_start');
}
