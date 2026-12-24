import { act, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { readFileSync } from 'node:fs';
import { afterAll, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { handleMessage, streamReady } from '#lib/stores/discussions.js';
import { crew, crewDirectory, namespace } from '#lib/stores/index.js';
import { page as mockPage, setPageData, setPageUrl } from '../../../vitest-mocks/app-state.svelte.js';
import type { DiscussionMessage } from '#lib/types/kubemoot.js';
import Page from './+page.svelte';

const T = '2026-11-21T22:24:06.000Z';
let seq = 0;
function msg(agentName: string, messageType: DiscussionMessage['messageType'], content: string, over: Partial<DiscussionMessage> = {}): DiscussionMessage {
	seq += 1;
	return { messageId: `m${seq}`, threadId: 'thread-a', agentName, messageType, content, channel: 'general', timestamp: T, ...over };
}

beforeAll(() => {
	// The default list shows the last 24 hours, so the clock is set to just after the fixed test threads.
	vi.useFakeTimers({ toFake: ['Date'] });
	vi.setSystemTime(new Date('2026-11-22T06:00:00Z'));
	vi.stubGlobal('EventSource', class { close() {} addEventListener() {} onmessage = null; onerror = null; onopen = null; });
	vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, json: async () => ({ items: [], channels: [], messages: [] }) }));
	const subject = 'kubemoot.discuss.crew-demo.demo.general.thread-a';
	const meta = { crew: 'demo', crewVersion: '1.0.0' };
	const all = [
		msg('human', 'thread_start', 'What are the two GPU temperatures?', { metadata: { ...meta, conversationId: 'c-1' } }),
		msg('coordinator', 'triage_result', 'triage'),
		msg('coordinator', 'subcommittee', 'Convened 1 agent'),
		msg('gpu-now', 'evaluating', 'Running tool-calling evaluation'),
		msg('gpu-now', 'agree', 'gpu-0: 33C'),
		msg('coordinator', 'synthesis', 'The two GPU temperatures are 33C and 36C.')
	];
	for (const m of all) handleMessage(m, subject);
});

describe('the Discussions page', () => {
	it('lists the stored messages of the opened thread, signals and synthesis included', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.message-card').length).toBeGreaterThanOrEqual(4));
		expect(screen.getAllByText(/The two GPU temperatures are 33C and 36C/).length).toBeGreaterThan(0);
		expect(screen.getByText('gpu-0: 33C')).toBeTruthy();
		expect(screen.getByText('Convened 1 agent')).toBeTruthy();
		// The crew pill names the crew only, not namespace/crew.
		const pills = [...container.querySelectorAll('.crew-badge')].map((e) => e.textContent?.trim());
		expect(pills.length).toBeGreaterThan(0);
		expect(pills.every((t) => t === 'demo')).toBe(true);
	});

	it('does not make the message list a scroll box of its own', () => {
		// A list with flex: 1 and overflow-y: auto shrank to zero height under the span graph.
		const css = readFileSync('src/routes/discussions/+page.svelte', 'utf8');
		const rule = /\.message-timeline \{[^}]*\}/.exec(css)?.[0] ?? '';
		expect(rule).not.toMatch(/overflow-y:\s*auto/);
		expect(rule).toMatch(/flex:\s*0 0 auto/);
	});
});

describe('following a live discussion', () => {
	it('shows the answer panel as working, then the answer, without a reload', async () => {
		const subject = 'kubemoot.discuss.crew-demo.demo.general.thread-live';
		const live = (agent: string, type: DiscussionMessage['messageType'], content: string, over: Partial<DiscussionMessage> = {}) =>
			msg(agent, type, content, { threadId: 'thread-live', timestamp: '2026-11-21T23:59:00.000Z', ...over });
		history.replaceState({}, '', '/dashboard/discussions?thread=thread-live');
		handleMessage(live('human', 'thread_start', 'Live question?', { metadata: { crew: 'demo', conversationId: 'c-live' } }), subject);
		const { container } = render(Page);
		await waitFor(() => expect(screen.getByText(/still working/)).toBeTruthy());

		await act(() => handleMessage(live('gpu-now', 'agree', 'gpu-0: 33C'), subject));
		await waitFor(() => expect(screen.getByText('gpu-0: 33C')).toBeTruthy());
		expect(screen.getByText(/still working/)).toBeTruthy();

		await act(() => handleMessage(live('coordinator', 'synthesis', 'Final live answer.'), subject));
		await waitFor(() => expect(screen.queryByText(/still working/)).toBeNull());
		expect(container.querySelector('.answer-body')?.textContent).toContain('Final live answer.');
	});
});

describe('the Moot list order', () => {
	it('lists each discussion once, newest activity first, with a date even when its start message has none', async () => {
		const subject = (id: string) => `kubemoot.discuss.crew-demo.demo.general.${id}`;
		const start = (id: string, at: string | undefined) => msg('human', 'thread_start', `Question ${id}?`, { threadId: id, timestamp: at, metadata: { crew: 'demo' } });
		handleMessage(start('ord-old', '2026-11-22T01:00:00.000Z'), subject('ord-old'));
		handleMessage(start('ord-new', '2026-11-22T05:00:00.000Z'), subject('ord-new'));
		handleMessage(start('ord-notime', undefined), subject('ord-notime'));
		handleMessage(msg('coordinator', 'synthesis', 'done', { threadId: 'ord-notime', timestamp: '2026-11-22T03:00:00.000Z' }), subject('ord-notime'));
		history.replaceState({}, '', '/dashboard/discussions');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBeGreaterThan(2));
		const rows = [...container.querySelectorAll('.card')].map((c) => c.textContent ?? '');
		const at = (q: string) => rows.findIndex((r) => r.includes(q));
		expect(at('Question ord-new?')).toBeLessThan(at('Question ord-notime?'));
		expect(at('Question ord-notime?')).toBeLessThan(at('Question ord-old?'));
		expect(rows.filter((r) => r.includes('Question ord-notime?'))).toHaveLength(1);
		expect(rows[at('Question ord-notime?')]).toMatch(/Nov \d+, \d+:\d+:\d+/);
	});
});

describe('the hover icon bars', () => {
	const writeText = vi.fn();
	beforeEach(() => {
		writeText.mockReset().mockResolvedValue(undefined);
		Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
		setPageData({ user: { username: 'alice' } });
		history.replaceState({}, '', '/dashboard/discussions?thread=thread-a');
	});

	it('puts a Copy bar on every message of an open discussion and copies that message\'s text', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.message-card').length).toBeGreaterThanOrEqual(4));
		const card = [...container.querySelectorAll<HTMLElement>('.message-card')].find((c) => c.textContent?.includes('gpu-0: 33C')) as HTMLElement;
		expect(card.classList.contains('has-hover-actions')).toBe(true);
		const buttons = card.querySelectorAll('[role="toolbar"] button');
		expect([...buttons].map((b) => b.getAttribute('aria-label'))).toEqual(['Copy message']);
		await fireEvent.click(buttons[0]);
		await waitFor(() => expect(writeText).toHaveBeenCalledWith('gpu-0: 33C'));
	});

	it('gives every list row Copy id and, to a signed-in person, Delete', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.row').length).toBeGreaterThan(0));
		const row = [...container.querySelectorAll<HTMLElement>('.row')].find((r) => r.textContent?.includes('What are the two GPU temperatures?')) as HTMLElement;
		expect([...row.querySelectorAll('[role="toolbar"] button')].map((b) => b.getAttribute('aria-label'))).toEqual(['Copy id', 'Delete conversation']);
		await fireEvent.click(row.querySelector('button[aria-label="Copy id"]') as HTMLElement);
		await waitFor(() => expect(writeText).toHaveBeenCalledWith('c-1: What are the two GPU temperatures?'));
	});

	it('leaves Delete off the rows of a visitor who is not signed in', async () => {
		setPageData({});
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.row').length).toBeGreaterThan(0));
		expect(container.querySelector('button[aria-label="Delete conversation"]')).toBeNull();
		expect(container.querySelector('button[aria-label="Copy id"]')).toBeTruthy();
	});

	it('asks before deleting a row\'s conversation and deletes nothing until told', async () => {
		const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ items: [], channels: [], messages: [] }) });
		vi.stubGlobal('fetch', fetchMock);
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.row').length).toBeGreaterThan(0));
		const row = [...container.querySelectorAll<HTMLElement>('.row')].find((r) => r.textContent?.includes('What are the two GPU temperatures?')) as HTMLElement;
		await fireEvent.click(row.querySelector('button[aria-label="Delete conversation"]') as HTMLElement);
		expect(screen.getByRole('alertdialog').textContent).toContain('What are the two GPU temperatures?');
		expect(fetchMock.mock.calls.some(([, init]) => (init as RequestInit | undefined)?.method === 'DELETE')).toBe(false);
		await fireEvent.click(screen.getByRole('button', { name: 'Keep it' }));
		expect(screen.queryByRole('alertdialog')).toBeNull();
	});
});

describe('opening a thread from a link', () => {
	const subjectOf = (id: string) => `kubemoot.discuss.crew-demo.demo.general.${id}`;
	const start = (id: string, question: string, at: string) =>
		msg('human', 'thread_start', question, { threadId: id, timestamp: at, metadata: { crew: 'demo', conversationId: `c-${id}` } });

	beforeEach(() => {
		setPageData({});
		setPageUrl('/dashboard/discussions');
	});

	it('keeps the thread the address names selected and in the address', async () => {
		handleMessage(start('open-a', 'Question open-a?', '2026-11-22T04:00:00.000Z'), subjectOf('open-a'));
		handleMessage(start('open-b', 'Question open-b?', '2026-11-22T05:00:00.000Z'), subjectOf('open-b'));
		history.replaceState({}, '', '/dashboard/discussions?thread=open-a');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.thread-query-full')?.textContent).toContain('Question open-a?'));
		expect(new URLSearchParams(mockPage.url.search).get('thread')).toBe('open-a');
	});

	it('shows a thread outside the filter with a note, and leaves the filter alone until Show all', async () => {
		// Older than the default last 24 hours.
		handleMessage(start('open-out', 'Out of range question?', '2026-11-10T04:00:00.000Z'), subjectOf('open-out'));
		history.replaceState({}, '', '/dashboard/discussions?thread=open-out');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.thread-query-full')?.textContent).toContain('Out of range question?'));
		expect(screen.getByText('Outside the current filter')).toBeTruthy();
		expect(mockPage.url.search).not.toContain('range=');
		await fireEvent.click(screen.getByRole('button', { name: 'Show all' }));
		await waitFor(() => expect(screen.queryByText('Outside the current filter')).toBeNull());
		expect(new URLSearchParams(mockPage.url.search).get('thread')).toBe('open-out');
	});

	it('falls back to the first thread when the requested one does not exist', async () => {
		streamReady.set(true); // the live feed is connected, so a thread it does not carry is unknown
		history.replaceState({}, '', '/dashboard/discussions?thread=no-such-thread');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.thread-query-full')).toBeTruthy());
		expect(container.querySelector('.thread-query-full')?.textContent).not.toBe('');
		expect(screen.queryByText('Outside the current filter')).toBeNull();
	});

	it('links a thread of a conversation to it, and a thread with none to nothing', async () => {
		handleMessage(start('open-conv', 'Has a conversation?', '2026-11-22T05:30:00.000Z'), subjectOf('open-conv'));
		handleMessage(msg('human', 'thread_start', 'A fitness thread?', { threadId: 'open-fit', timestamp: '2026-11-22T05:31:00.000Z', metadata: { crew: 'demo' } }), subjectOf('open-fit'));
		history.replaceState({}, '', '/dashboard/discussions?thread=open-conv');
		const { container, unmount } = render(Page);
		await waitFor(() => expect(container.querySelector('.thread-query-full')?.textContent).toContain('Has a conversation?'));
		await fireEvent.click(screen.getByRole('button', { name: 'Actions' }));
		const href = screen.getByRole('menuitem', { name: 'View associated conversation' }).getAttribute('href') ?? '';
		const query = new URLSearchParams(href.split('?')[1]);
		expect(query.get('conversation')).toBe('c-open-conv');
		expect(query.get('thread')).toBe('open-conv');
		unmount();

		history.replaceState({}, '', '/dashboard/discussions?thread=open-fit');
		const second = render(Page);
		await waitFor(() => expect(second.container.querySelector('.thread-query-full')?.textContent).toContain('A fitness thread?'));
		await fireEvent.click(screen.getByRole('button', { name: 'Actions' }));
		expect(screen.queryByRole('menuitem', { name: 'View associated conversation' })).toBeNull();
	});
});

describe('the empty list names the Moot inside the sentence', () => {
	it('says the Moot in plain words, with no parenthesis', async () => {
		namespace.set('oguide');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.empty-state')?.textContent).toContain('No discussions in the oguide Moot since this page opened.'));
		expect(container.querySelector('.empty-state')?.textContent).not.toContain('(');
		namespace.set('');
	});

});

describe('the empty list', () => {
	it('says only the live feed is empty and links to the earlier conversations', async () => {
		namespace.set('oguide');
		crew.set('');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.empty-state')?.textContent).toContain('No discussions in the oguide Moot since this page opened.'));
		const link = container.querySelector('.empty-state a');
		expect(link?.textContent).toBe('Conversations');
		expect(link?.getAttribute('href')).toContain('/conversations');
		expect(container.querySelector('.empty-state')?.textContent).not.toContain('(');
		namespace.set('');
	});

	it('with a Moot and crew chosen, links to Conversations and leaves that Moot and crew chosen', async () => {
		namespace.set('oguide');
		crew.set('quiet');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.empty-state')?.textContent).toContain('No discussions in the oguide Moot since this page opened.'));
		const link = container.querySelector('.empty-state a') as HTMLAnchorElement;
		expect(link.getAttribute('href')).toMatch(/\/conversations$/);
		await fireEvent.click(link);
		expect(get(namespace)).toBe('oguide');
		expect(get(crew)).toBe('quiet');
		namespace.set('');
		crew.set('');
	});
});

describe('the chosen Moot and crew', () => {
	const PILOT = 'Pilot pods question?';
	const SHELL = 'Shell question?';
	const rows = (container: HTMLElement) => [...container.querySelectorAll('.card .query')].map((e) => e.textContent?.trim());
	const open = (container: HTMLElement) => container.querySelector('.thread-query-full')?.textContent ?? '';
	const choose = (ns: string, name: string) => {
		namespace.set(ns);
		crew.set(name);
	};
	const ask = (id: string, question: string, scope: string) =>
		handleMessage(msg('human', 'thread_start', question, { threadId: id, timestamp: '2026-11-22T05:30:00.000Z' }), `kubemoot.discuss.${scope}.general.${id}`);

	beforeAll(() => {
		ask('s-pilot', PILOT, 'pilot.homelab-pilot');
		ask('s-shell', SHELL, 'shell.homelab-shell');
		ask('s-other', 'Other crew question?', 'shell.other');
		handleMessage(msg('human', 'thread_start', 'Question of no known crew?', { threadId: 's-unknown', timestamp: '2026-11-22T05:30:00.000Z' }));
	});
	beforeEach(() => {
		setPageData({});
		setPageUrl('/dashboard/discussions');
		history.replaceState({}, '', '/dashboard/discussions');
		crewDirectory.set([
			{ namespace: 'pilot', crew: 'homelab-pilot', displayName: 'Pilot' },
			{ namespace: 'shell', crew: 'homelab-shell', displayName: 'Shell' },
			{ namespace: 'shell', crew: 'other', displayName: 'Other' }
		]);
		choose('pilot', 'homelab-pilot');
	});
	afterAll(() => {
		crewDirectory.set([]);
		choose('', '');
	});

	it('lists only the chosen crew, and only that one again after a switch', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(rows(container)).toEqual([PILOT]));
		await waitFor(() => expect(open(container)).toContain(PILOT));
		await act(() => choose('shell', 'homelab-shell'));
		await waitFor(() => expect(rows(container)).toEqual([SHELL]));
		expect(open(container)).toContain(SHELL);
	});

	it('closes a thread a link opened once the person chooses another Moot', async () => {
		history.replaceState({}, '', '/dashboard/discussions?thread=s-pilot');
		const { container } = render(Page);
		await waitFor(() => expect(open(container)).toContain(PILOT));
		await act(() => choose('shell', 'homelab-shell'));
		await waitFor(() => expect(open(container)).toContain(SHELL));
		expect(open(container)).not.toContain(PILOT);
		expect(mockPage.url.search).not.toContain('s-pilot');
	});

	it('does not open a linked thread that arrives after the person chose another Moot', async () => {
		// The feed is still connecting, so the linked thread is not yet known to be missing.
		streamReady.set(false);
		history.replaceState({}, '', '/dashboard/discussions?thread=s-late');
		const { container } = render(Page);
		await waitFor(() => expect(rows(container)).toEqual([PILOT]));
		expect(open(container)).toBe('');
		await act(() => choose('shell', 'homelab-shell'));
		await act(() => ask('s-late', 'Late pilot question?', 'pilot.homelab-pilot'));
		await waitFor(() => expect(open(container)).toContain(SHELL));
		expect(open(container)).not.toContain('Late pilot question?');
		expect(mockPage.url.search).not.toContain('s-late');
	});

	it('leaves nothing open, and no thread in the address, when the new crew has none', async () => {
		crewDirectory.set([
			{ namespace: 'pilot', crew: 'homelab-pilot', displayName: 'Pilot' },
			{ namespace: 'quiet', crew: 'quiet', displayName: 'Quiet' }
		]);
		history.replaceState({}, '', '/dashboard/discussions?thread=s-pilot');
		const { container } = render(Page);
		await waitFor(() => expect(open(container)).toContain(PILOT));
		await act(() => choose('quiet', 'quiet'));
		await waitFor(() => expect(container.querySelector('.thread-query-full')).toBeNull());
		expect(rows(container)).toEqual([]);
		expect(mockPage.url.search).not.toContain('s-pilot');
	});
});
