// Reads a conversation's turns through the crew's door as the signed-in person: the door's state
// answer gives each turn's question and where it stands, and the turn's own stream (from the
// moment the turn began) replays its answer. The dashboard's bus credential is the observer and
// holds no stored data, so a conversation that began before the page opened is read only this way.

import { parseEvents } from '#lib/ask-client.js';
import { callGateway, relayRefusal } from './gateway.js';
import type { ConversationState, TurnStatus } from '#lib/types/bus.js';
import type { TurnView } from '#lib/door-conversations.js';

/** How many of the newest finished turns have their answer read; an older one is shown with its question only. */
export const MAX_ANSWERED_TURNS = 20;
/** How many answers are read at once. */
const READ_CONCURRENCY = 4;
/** A safety net for one answer's stream, never the normal end: a finished turn's stream ends at its close. */
const ANSWER_READ_LIMIT_MS = 15_000;

interface StreamEvent {
	type?: string;
	content?: string;
	outcome?: string;
}

/** What a turn's stream said: its answer, when the stream carried one, and whether the person stopped the turn. */
export interface ReadAnswer {
	answer: string;
	stopped: boolean;
}

/** Folds the events of one turn's stream into its answer; a stop is no answer. */
export function answerOf(events: readonly StreamEvent[]): ReadAnswer {
	let answer = '';
	let stopped = false;
	for (const ev of events) {
		if (ev.type === 'synthesis') {
			if (ev.outcome === 'stopped') stopped = true;
			else answer = ev.content ?? answer;
		} else if (ev.type === 'done' && ev.outcome === 'stopped') stopped = true;
	}
	return { answer, stopped };
}

/** Whether a turn has ended, so its stream ends with it and its answer can be read. */
export function isFinished(turn: TurnStatus): boolean {
	return turn.threadId !== undefined && (turn.state === 'finished' || turn.state === 'stopped');
}

/** Reads one turn's stream to its close (or the safety limit) and returns the events it held. */
async function readTurnStream(namespace: string, crew: string, conversationId: string, startedAt: string | undefined, headers: Record<string, string>): Promise<StreamEvent[]> {
	const since = startedAt ? `?since=${encodeURIComponent(startedAt)}` : '';
	const upstream = await callGateway(namespace, crew, `/api/v1/discussions/${crew}/${conversationId}/stream${since}`, {
		headers,
		signal: AbortSignal.timeout(ANSWER_READ_LIMIT_MS)
	});
	if (!upstream?.ok || !upstream.body) return [];
	const reader = upstream.body.getReader();
	const decoder = new TextDecoder();
	const events: StreamEvent[] = [];
	let buffer = '';
	try {
		for (;;) {
			const { value, done } = await reader.read();
			if (done) break;
			buffer += decoder.decode(value, { stream: true });
			const parsed = parseEvents(buffer);
			buffer = parsed.rest;
			events.push(...parsed.events);
			if (parsed.events.some((e) => e.type === 'done')) break;
		}
	} catch {
		// the safety limit or a dropped stream: what was read so far is what the turn shows
	} finally {
		await reader.cancel().catch(() => undefined);
	}
	return events;
}

/** The turn as the page shows it: its question, state and times, with the answer when one was read. */
function viewOf(turn: TurnStatus, read: ReadAnswer | undefined): TurnView {
	return {
		threadId: turn.threadId,
		question: turn.question ?? '',
		state: turn.state,
		startedAt: turn.startedAt,
		endedAt: turn.endedAt,
		answer: read?.answer ?? '',
		stopped: read?.stopped || turn.state === 'stopped'
	};
}

/** Runs `work` over the items a few at a time, keeping the order of the results. */
async function inBatches<T, R>(items: readonly T[], work: (item: T) => Promise<R>): Promise<R[]> {
	const results = new Array<R>(items.length);
	let next = 0;
	const worker = async (): Promise<void> => {
		while (next < items.length) {
			const i = next++;
			results[i] = await work(items[i]);
		}
	};
	await Promise.all(Array.from({ length: Math.min(READ_CONCURRENCY, items.length) }, worker));
	return results;
}

/** The result of reading a conversation: its turns, or the response to send instead (a refusal of the door). */
export type TurnsRead = { ok: true; turns: TurnView[] } | { ok: false; response: Response };

/** Reads the conversation's turns through the door; a refusal of the state read comes back as the response to send. */
export async function readTurns(namespace: string, crew: string, conversationId: string, headers: Record<string, string>): Promise<TurnsRead | null> {
	const upstream = await callGateway(namespace, crew, `/api/v1/discussions/${crew}/${conversationId}/state`, { headers });
	if (!upstream) return null;
	if (!upstream.ok) return { ok: false, response: await relayRefusal(upstream) };
	const state = (await upstream.json()) as ConversationState;
	const turns = state.turns ?? [];
	const answered = new Set(turns.filter(isFinished).slice(-MAX_ANSWERED_TURNS));
	const reads = await inBatches(turns, async (turn) =>
		answered.has(turn) ? answerOf(await readTurnStream(namespace, crew, conversationId, turn.startedAt, headers)) : undefined
	);
	return { ok: true, turns: turns.map((turn, i) => viewOf(turn, reads[i])) };
}
