// @vitest-environment node
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { BearerToken } from './auth/bearer-token';
import { runWithIdentity } from './auth/identity';

const mocks = vi.hoisted(() => ({ getCrew: vi.fn(), getMootDoorAddress: vi.fn(async () => '') }));
vi.mock('./k8s/kubemoot-crds.js', () => ({ getCrew: mocks.getCrew }));
vi.mock('./k8s/moot-door.js', async (original) => ({
	...(await original<typeof import('./k8s/moot-door.js')>()),
	getMootDoorAddress: mocks.getMootDoorAddress
}));
vi.mock('./scope.js', () => ({ guardNamespace: async () => null }));

import { answerOf, isFinished, readTurns } from './conversation-turns';

const asCaller = <T>(fn: () => T) =>
	runWithIdentity({ kind: 'caller', username: 'u', token: new BearerToken('callers-token'), ended: new AbortController().signal }, fn);

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const sse = (...events: object[]) => new Response(events.map((e) => `data: ${JSON.stringify(e)}\n\n`).join(''), { status: 200, headers: { 'Content-Type': 'text/event-stream' } });

let fetchMock: ReturnType<typeof vi.fn<(url: string, init: { headers: Record<string, string> }) => Promise<Response>>>;
beforeEach(() => {
	fetchMock = vi.fn<(url: string, init: { headers: Record<string, string> }) => Promise<Response>>();
	vi.stubGlobal('fetch', fetchMock);
	mocks.getMootDoorAddress.mockReset().mockResolvedValue('');
});
afterEach(() => vi.unstubAllGlobals());

describe('answerOf', () => {
	it('is the synthesis, and a stop is no answer', () => {
		expect(answerOf([{ type: 'phase' }, { type: 'synthesis', content: 'The answer.' }, { type: 'done' }])).toEqual({ answer: 'The answer.', stopped: false });
		expect(answerOf([{ type: 'synthesis', content: 'partial', outcome: 'stopped' }, { type: 'done', outcome: 'stopped' }])).toEqual({ answer: '', stopped: true });
		expect(answerOf([])).toEqual({ answer: '', stopped: false });
	});
});

describe('isFinished', () => {
	it('is a turn that has a thread and has ended', () => {
		expect(isFinished({ threadId: 't', state: 'finished' })).toBe(true);
		expect(isFinished({ threadId: 't', state: 'stopped' })).toBe(true);
		expect(isFinished({ threadId: 't', state: 'running' })).toBe(false);
		expect(isFinished({ state: 'queued', question: 'q' })).toBe(false);
		expect(isFinished({ state: 'finished' })).toBe(false);
	});
});

describe('readTurns', () => {
	it('reads the questions from the door state and each ended turn answer from its own stream, since the turn began', async () => {
		fetchMock.mockImplementation(async (url) => {
			if (url.endsWith('/state')) {
				return json({ conversationId: 'c-1', state: 'finished', turns: [
					{ threadId: 't-1', question: 'First?', state: 'finished', startedAt: '2026-12-02T10:00:00Z', endedAt: '2026-12-02T10:01:00Z' },
					{ threadId: 't-2', question: 'Second?', state: 'finished', startedAt: '2026-12-02T10:04:00Z' }
				] });
			}
			const since = new URL(url).searchParams.get('since');
			return sse({ type: 'thread_found' }, { type: 'synthesis', content: since?.startsWith('2026-12-02T10:00') ? 'One.' : 'Two.' }, { type: 'done' });
		});
		const read = await asCaller(async () => readTurns('team-a', 'alpha', 'c-1', {}));
		expect(read).toMatchObject({ ok: true });
		if (!read?.ok) return;
		expect(read.turns.map((t) => [t.question, t.answer])).toEqual([['First?', 'One.'], ['Second?', 'Two.']]);
		const calls = fetchMock.mock.calls.map(([u, init]) => [u, init.headers.Authorization]);
		expect(calls.every(([, auth]) => auth === 'Bearer callers-token')).toBe(true);
		expect(calls.some(([u]) => String(u).includes('/api/v1/discussions/alpha/c-1/stream?since='))).toBe(true);
	});

	it('reads no stream for a turn that has not ended, and keeps its question and state', async () => {
		fetchMock.mockResolvedValue(json({ conversationId: 'c-1', state: 'running', turns: [{ threadId: 't-1', question: 'Working?', state: 'running' }, { question: 'Waiting?', state: 'queued', queuePosition: 2 }] }));
		const read = await asCaller(async () => readTurns('team-a', 'alpha', 'c-1', {}));
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(read?.ok && read.turns.map((t) => [t.question, t.state, t.answer])).toEqual([['Working?', 'running', ''], ['Waiting?', 'queued', '']]);
	});

	it('passes the access reason on to the state and the stream', async () => {
		fetchMock.mockImplementation(async (url) => (url.endsWith('/state') ? json({ turns: [{ threadId: 't-1', question: 'Q', state: 'finished', startedAt: '2026-12-02T10:00:00Z' }] }) : sse({ type: 'done' })));
		await asCaller(async () => readTurns('team-a', 'alpha', 'c-1', { 'Kubemoot-Access-Reason': 'checking' }));
		expect(fetchMock.mock.calls.map(([, init]) => init.headers['Kubemoot-Access-Reason'])).toEqual(['checking', 'checking']);
	});

	it("returns the door's refusal as the response to send, with its status", async () => {
		fetchMock.mockResolvedValue(json({ error: 'not found' }, 404));
		const read = await asCaller(async () => readTurns('team-a', 'alpha', 'c-1', {}));
		expect(read?.ok).toBe(false);
		if (read && !read.ok) expect(read.response.status).toBe(404);
	});

	it('keeps the question of a turn whose stream cannot be read', async () => {
		fetchMock.mockImplementation(async (url) => (url.endsWith('/state') ? json({ turns: [{ threadId: 't-1', question: 'Q?', state: 'finished' }] }) : json({}, 500)));
		const read = await asCaller(async () => readTurns('team-a', 'alpha', 'c-1', {}));
		expect(read?.ok && read.turns[0]).toMatchObject({ question: 'Q?', answer: '' });
	});

	it('is null when nobody is signed in', async () => {
		expect(await readTurns('team-a', 'alpha', 'c-1', {})).toBeNull();
	});
});
