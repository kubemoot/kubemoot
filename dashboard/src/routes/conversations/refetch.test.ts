// An open listed conversation is read once while nothing changes, and again while the crew works.
import { render } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { crewDirectory, mootDirectory } from '#lib/stores/crews.js';
import { crew } from '#lib/stores/selection.js';
import { namespace } from '#lib/stores/namespace.js';
import { setPageData, setPageUrl } from '../../../vitest-mocks/app-state.svelte';
import Page from './+page.svelte';

const AT = '2026-12-02T10:00:00Z';
const LATENCY_MS = 20;

const reads = { turns: 0, state: 0 };
let turnState = 'finished';

function answer(url: string): unknown {
	if (url.endsWith('/turns')) {
		reads.turns++;
		return { turns: [{ threadId: 't-1', question: 'Which pod?', state: turnState, startedAt: AT, answer: turnState === 'finished' ? 'The api pod.' : '', stopped: false }] };
	}
	if (url.endsWith('/state')) {
		reads.state++;
		return { conversationId: 'c-1', state: turnState === 'finished' ? 'idle' : 'running', turns: [{ threadId: 't-1', question: 'Which pod?', state: turnState }] };
	}
	if (url.endsWith('/conversations')) return { conversations: [{ conversationId: 'c-1', question: 'Which pod?', startedAt: AT, lastTurnAt: AT, turns: 1 }] };
	return { items: [] };
}

beforeEach(() => {
	vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
	vi.setSystemTime(new Date('2026-12-02T12:00:00Z'));
	vi.stubGlobal('EventSource', class { close() {} addEventListener() {} onmessage = null; onerror = null; onopen = null; });
	// Each answer takes a little time, so a loop of reads is counted instead of starving the test.
	vi.stubGlobal('fetch', vi.fn(async (url: string) => {
		await new Promise((resolve) => setTimeout(resolve, LATENCY_MS));
		return new Response(JSON.stringify(answer(url)));
	}));
	Object.assign(reads, { turns: 0, state: 0 });
	turnState = 'finished';
	sessionStorage.clear();
	crewDirectory.set([{ namespace: 'team-guide', crew: 'guide', displayName: 'Guide' }]);
	mootDirectory.set([{ name: 'team-guide', namespace: 'team-guide', canListAll: false }]);
	namespace.set('team-guide');
	crew.set('guide');
	setPageUrl('/dashboard/conversations');
	setPageData({ user: { username: 'alice' } });
});
afterEach(() => {
	vi.useRealTimers();
	vi.unstubAllGlobals();
});

describe('reading the open conversation', () => {
	it('does not read it again and again while nothing changes', async () => {
		const { container } = render(Page);
		await vi.advanceTimersByTimeAsync(2000);
		expect(container.querySelector('.bubble.crew')?.textContent).toContain('The api pod.');
		// One read on opening, and at most one more for the messages that read brought.
		expect(reads.turns).toBeLessThanOrEqual(2);
		expect(reads.state).toBeLessThanOrEqual(2);
		const before = { ...reads };
		await vi.advanceTimersByTimeAsync(20000);
		expect(reads).toEqual(before);
	});

	it('keeps following a question in flight and shows its answer when it finishes', async () => {
		turnState = 'running';
		const { container } = render(Page);
		await vi.advanceTimersByTimeAsync(2000);
		expect(reads.state).toBeLessThanOrEqual(2);
		const early = reads.state;
		await vi.advanceTimersByTimeAsync(9000);
		expect(reads.state - early).toBeGreaterThanOrEqual(2);
		expect(reads.state - early).toBeLessThanOrEqual(3);
		turnState = 'finished';
		await vi.advanceTimersByTimeAsync(6000);
		expect(container.querySelector('.bubble.crew')?.textContent).toContain('The api pod.');
		const after = { ...reads };
		await vi.advanceTimersByTimeAsync(20000);
		expect(reads).toEqual(after);
	});
});
