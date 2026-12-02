import { describe, expect, it, vi } from 'vitest';
import { threadConversationId } from '#lib/conversation-export.js';
import { chatTurns } from '#lib/chat-view.js';
import { conversationTitle } from '#lib/conversation-actions.js';
import { fetchTurns, isNameless, listDoorConversations, parseDoorList, standIn, withListed, type DoorConversation, type TurnView } from './door-conversations.js';
import type { Thread } from '#lib/stores/discussions.js';
import type { DiscussionMessage } from '#lib/types/kubemoot.js';

const scope = { namespace: 'team-a', crew: 'alpha' };
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

const listed = (id: string, over: Partial<DoorConversation> = {}): DoorConversation => ({
	conversationId: id,
	question: `Question of ${id}?`,
	startedAt: '2026-12-02T10:00:00Z',
	lastTurnAt: '2026-12-02T10:05:00Z',
	turns: 1,
	...over
});

function feedThread(conversationId: string, threadId: string, withStart = true): Thread {
	const base = { threadId, agentName: 'coordinator', channel: 'general', timestamp: '2026-12-02T10:00:01Z' };
	const messages = [
		...(withStart ? [{ ...base, messageId: `${threadId}-s`, messageType: 'thread_start', content: 'From the feed?', metadata: { conversationId } }] : []),
		{ ...base, messageId: `${threadId}-a`, messageType: 'synthesis', content: 'An answer.' }
	] as unknown as DiscussionMessage[];
	return { threadId, channel: 'general', userQuery: '', startedBy: 'human', startedAt: base.timestamp, messages, status: 'closed', namespace: 'team-a', crew: 'alpha', agreeCount: 0, concernCount: 0, blockCount: 0, standAsideCount: 0, advisoryCount: 0, proposalCount: 0, contributorCount: 0, declineCount: 0 };
}

describe('parseDoorList', () => {
	it('reads the entries with their first question, and the owner when the door names one', () => {
		const list = parseDoorList({ conversations: [{ conversationId: 'c-1', question: 'Why?', startedAt: 's', lastTurnAt: 'l', turns: 2, owner: 'ab12' }, { conversationId: 'c-2' }] });
		expect(list).toEqual([
			{ conversationId: 'c-1', question: 'Why?', startedAt: 's', lastTurnAt: 'l', turns: 2, owner: 'ab12' },
			{ conversationId: 'c-2', question: '', startedAt: '', lastTurnAt: '', turns: 0 }
		]);
	});

	it('drops an entry with no id and takes any other shape as an empty list', () => {
		expect(parseDoorList({ conversations: [{ question: 'x' }, null, 7] })).toEqual([]);
		expect(parseDoorList(null)).toEqual([]);
		expect(parseDoorList({ conversations: 'no' })).toEqual([]);
	});
});

describe('listDoorConversations', () => {
	it("asks for the person's own with no reason and no all parameter", async () => {
		const fetchFn = vi.fn(async () => json({ conversations: [{ conversationId: 'c-1' }] }));
		expect(await listDoorConversations(fetchFn as never, scope)).toHaveLength(1);
		expect(fetchFn).toHaveBeenCalledWith('/api/gateway/team-a/alpha/conversations', undefined);
	});

	it('asks for every caller with all=true and the reason in the access-reason header', async () => {
		const fetchFn = vi.fn(async () => json({ conversations: [] }));
		await listDoorConversations(fetchFn, scope, { reason: 'checking a stuck run' });
		expect(fetchFn).toHaveBeenCalledWith('/api/gateway/team-a/alpha/conversations?all=true', { headers: { 'Kubemoot-Access-Reason': 'checking a stuck run' } });
	});

	it("throws the door's refusal in its words for a 403", async () => {
		const fetchFn = vi.fn(async () => json({ error: 'You do not have permission to use this crew.' }, 403));
		await expect(listDoorConversations(fetchFn as never, scope)).rejects.toMatchObject({ status: 403, message: expect.stringContaining('permission') });
	});
});

describe('fetchTurns', () => {
	it('returns the turns, passing the reason on only when one is given', async () => {
		const fetchFn = vi.fn(async () => json({ turns: [{ question: 'Q', answer: 'A', state: 'finished', stopped: false }] }));
		expect(await fetchTurns(fetchFn as never, scope, 'c-1')).toHaveLength(1);
		expect(fetchFn).toHaveBeenLastCalledWith('/api/gateway/team-a/alpha/c-1/turns', undefined);
		await fetchTurns(fetchFn, scope, 'c-1', 'why');
		expect(fetchFn).toHaveBeenLastCalledWith('/api/gateway/team-a/alpha/c-1/turns', { headers: { 'Kubemoot-Access-Reason': 'why' } });
	});

	it('is null when the door refuses, answers something else, or cannot be reached', async () => {
		expect(await fetchTurns((async () => json({ error: 'no' }, 404)), scope, 'c-1')).toBeNull();
		expect(await fetchTurns((async () => json({ turns: 'x' })), scope, 'c-1')).toBeNull();
		expect(await fetchTurns((async () => Promise.reject(new Error('offline'))), scope, 'c-1')).toBeNull();
	});
});

describe('standIn', () => {
	it('is a thread of the first question, named by it, never "Question not loaded yet"', () => {
		const thread = standIn(listed('c-1'), scope, []);
		expect(thread).not.toBeNull();
		expect(threadConversationId(thread as Thread)).toBe('c-1');
		expect(conversationTitle(thread as Thread)).toBe('Question of c-1?');
		expect(isNameless(thread as Thread)).toBe(false);
	});

	it('carries the time of the last turn, so the list orders it by its latest activity', () => {
		const thread = standIn(listed('c-1'), scope, []) as Thread;
		expect(thread.messages.at(-1)).toMatchObject({ messageType: 'thread_close', timestamp: '2026-12-02T10:05:00Z' });
		expect(thread.startedAt).toBe('2026-12-02T10:00:00Z');
	});

	it('is null when the live feed already shows the conversation and no turns were read', () => {
		expect(standIn(listed('c-1'), scope, [feedThread('c-1', 't-1')])).toBeNull();
	});

	it('holds every turn read, with its question and answer, as a chat', () => {
		const turns: TurnView[] = [
			{ threadId: 't-1', question: 'First?', state: 'finished', startedAt: '2026-12-02T10:00:00Z', endedAt: '2026-12-02T10:01:00Z', answer: 'One.', stopped: false },
			{ threadId: 't-2', question: 'Second?', state: 'finished', startedAt: '2026-12-02T10:04:00Z', endedAt: '2026-12-02T10:05:00Z', answer: 'Two.', stopped: false }
		];
		const thread = standIn(listed('c-1', { turns: 2 }), scope, [], turns) as Thread;
		expect(chatTurns(thread.messages).map((t) => [t.from, t.text])).toEqual([['you', 'First?'], ['crew', 'One.'], ['you', 'Second?'], ['crew', 'Two.']]);
	});

	it('leaves out the turns the live feed already shows, so none is listed twice', () => {
		const turns: TurnView[] = [
			{ threadId: 't-1', question: 'First?', state: 'finished', answer: 'One.', stopped: false },
			{ threadId: 't-2', question: 'Second?', state: 'finished', answer: 'Two.', stopped: false }
		];
		const thread = standIn(listed('c-1', { turns: 2 }), scope, [feedThread('c-1', 't-2')], turns) as Thread;
		expect(chatTurns(thread.messages).map((t) => t.text)).toEqual(['First?', 'One.']);
	});

	it('marks a turn the person stopped as stopped, with no answer text', () => {
		const turns: TurnView[] = [{ threadId: 't-1', question: 'Stop me?', state: 'stopped', answer: '', stopped: true }];
		const thread = standIn(listed('c-1'), scope, [], turns) as Thread;
		expect(chatTurns(thread.messages).map((t) => [t.from, Boolean(t.stopped)])).toEqual([['you', false], ['crew', true]]);
	});
});

describe('withListed', () => {
	it('adds a stand-in for each listed conversation the feed does not show, and none for one it does', () => {
		const feed = feedThread('c-feed', 't-feed');
		const out = withListed([feed], [listed('c-1'), listed('c-feed')], scope);
		expect(out.map((t) => threadConversationId(t) ?? t.threadId).toSorted((a, b) => a.localeCompare(b))).toEqual(['c-1', 'c-feed']);
	});

	it('adds nothing with no crew chosen', () => {
		expect(withListed([], [listed('c-1')], null)).toEqual([]);
	});

	it('uses the turns read for a conversation when there are some', () => {
		const turns = new Map([['c-1', [{ threadId: 't-1', question: 'Read?', state: 'finished', answer: 'Yes.', stopped: false }] as TurnView[]]]);
		const [thread] = withListed([], [listed('c-1')], scope, turns);
		expect(chatTurns(thread.messages).map((t) => t.text)).toEqual(['Read?', 'Yes.']);
	});
});

describe('isNameless', () => {
	it('is a thread the feed holds without its opening message', () => {
		expect(isNameless(feedThread('c-1', 't-1', false))).toBe(true);
		expect(isNameless(feedThread('c-1', 't-1', true))).toBe(false);
	});
});
