// The Discussions store reads the live feed only: the history route answers 501, so nothing asks for it.
import { afterEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';

const SUBJECT = 'kubemoot.discuss.team.pilot.general.t1';

const feed: { last?: FakeSource } = {};

class FakeSource {
	url: string;
	onopen: (() => void) | null = null;
	onmessage: ((event: { data: string }) => void) | null = null;
	onerror: (() => void) | null = null;
	constructor(url: string) {
		this.url = url;
		feed.last = this;
	}
	close() {}
	addEventListener() {}
	send(envelope: object) {
		this.onmessage?.({ data: JSON.stringify(envelope) });
	}
}

async function fresh() {
	vi.resetModules();
	return import('./discussions');
}

afterEach(() => {
	vi.unstubAllGlobals();
	feed.last = undefined;
});

describe('the discussions store', () => {
	it('opens the live feed and requests no history', async () => {
		const fetchSpy = vi.fn();
		vi.stubGlobal('fetch', fetchSpy);
		vi.stubGlobal('EventSource', FakeSource);
		const store = await fresh();
		store.initDiscussions();
		expect(fetchSpy).not.toHaveBeenCalled();
		expect(feed.last?.url).toContain('/api/nats/subscribe');
		expect(feed.last?.url).not.toContain('history');
		expect('loadOlder' in store || 'hasOlder' in store || 'loadThreadBySubject' in store || 'ensureThreadLoaded' in store).toBe(false);
	});

	it('is ready when the feed connects and lists the threads it carries', async () => {
		vi.stubGlobal('fetch', vi.fn());
		vi.stubGlobal('EventSource', FakeSource);
		const store = await fresh();
		store.initDiscussions();
		expect(get(store.streamReady)).toBe(false);
		feed.last?.send({ type: 'connected' });
		expect(get(store.streamReady)).toBe(true);
		const data = { messageId: 'm1', threadId: 't1', agentName: 'human', messageType: 'thread_start', content: 'Question?', channel: 'general', timestamp: '2026-01-01T00:00:00.000Z' };
		feed.last?.send({ type: 'message', subject: SUBJECT, data: JSON.stringify(data) });
		expect(get(store.sortedThreads).map((t) => t.threadId)).toEqual(['t1']);
		expect(get(store.sortedThreads)[0].userQuery).toBe('Question?');
	});

	it('ignores a malformed message and keeps running', async () => {
		vi.stubGlobal('fetch', vi.fn());
		vi.stubGlobal('EventSource', FakeSource);
		const store = await fresh();
		store.initDiscussions();
		feed.last?.onmessage?.({ data: 'not json' });
		feed.last?.send({ type: 'message', data: JSON.stringify({ nothing: true }) });
		expect(get(store.sortedThreads)).toEqual([]);
	});
});
