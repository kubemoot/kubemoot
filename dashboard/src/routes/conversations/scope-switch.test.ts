// The Conversations page when the top bar moves to another Moot: the list, the open conversation
// and a question in flight stay with the crew they belong to.
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { tick } from 'svelte';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { forgetThreads, handleMessage } from '#lib/stores/discussions.js';
import { crewDirectory, mootDirectory } from '#lib/stores/crews.js';
import { crew } from '#lib/stores/selection.js';
import { namespace } from '#lib/stores/namespace.js';
import type { DiscussionMessage } from '#lib/types/kubemoot.js';
import { page, setPageData, setPageUrl } from '../../../vitest-mocks/app-state.svelte';
import Page from './+page.svelte';

const AT = '2026-12-02T10:00:00Z';
const PILOT_QUESTION = 'Show me any failing pods.';
const SHELL_QUESTION = 'Which shell am I in?';
const PILOT_LIST = '/api/gateway/pilot/homelab-pilot/conversations';
const SHELL_LIST = '/api/gateway/shell/homelab-shell/conversations';

const json = (body: unknown) => new Response(JSON.stringify(body));
const listed = (conversationId: string, question: string) => ({ conversations: [{ conversationId, question, startedAt: AT, lastTurnAt: AT, turns: 1 }] });
const titles = (container: HTMLElement) => [...container.querySelectorAll('.card .query')].map((e) => e.textContent?.trim());
const bubbles = (container: HTMLElement) => [...container.querySelectorAll('.bubble')].map((e) => e.textContent).join(' ');

/** Set to hold back the shell door's list until the test answers it. */
let holdShell = false;
let answerShell: (r: Response) => void = () => {};
/** Set to hold back the crew's taking of a question until the test answers it. */
let holdAsk = false;
let answerAsk: (r: Response) => void = () => {};

function serve(url: string): Promise<Response> {
	if (url === SHELL_LIST && holdShell) return new Promise((resolve) => (answerShell = resolve));
	if (url === SHELL_LIST) return Promise.resolve(json(listed('c-shell', SHELL_QUESTION)));
	if (url === PILOT_LIST) return Promise.resolve(json(listed('c-pilot', PILOT_QUESTION)));
	if (url.endsWith('/ask') && holdAsk) return new Promise((resolve) => (answerAsk = resolve));
	if (url.endsWith('/ask')) return Promise.resolve(json({ conversationId: 'c-asked', requestedAt: AT }));
	if (url.includes('/stream')) return Promise.resolve(new Response('data: {"type":"phase","agent":"coordinator"}\n\n'));
	return Promise.resolve(json({ items: [], turns: [] }));
}

function pilotThreadOnFeed() {
	const message: DiscussionMessage = { messageId: 'm-live', threadId: 't-live', agentName: 'human', messageType: 'thread_start', content: 'Live pilot question?', channel: 'general', timestamp: AT, metadata: { conversationId: 'c-live' } };
	handleMessage(message, 'kubemoot.discuss.pilot.homelab-pilot.general.t-live');
}

/** What the top bar does when a person picks another Moot. */
function chooseMoot(ns: string, name: string) {
	namespace.set(ns);
	crew.set(name);
}

beforeAll(() => {
	vi.useFakeTimers({ toFake: ['Date'] });
	vi.setSystemTime(new Date('2026-12-02T12:00:00Z'));
	vi.stubGlobal('EventSource', class { close() {} addEventListener() {} onmessage = null; onerror = null; onopen = null; });
});

beforeEach(() => {
	holdShell = false;
	holdAsk = false;
	sessionStorage.clear();
	forgetThreads(['t-live']);
	crewDirectory.set([
		{ namespace: 'pilot', crew: 'homelab-pilot', displayName: 'Pilot' },
		{ namespace: 'shell', crew: 'homelab-shell', displayName: 'Shell' }
	]);
	mootDirectory.set([
		{ name: 'pilot', namespace: 'pilot', canListAll: false },
		{ name: 'shell', namespace: 'shell', canListAll: false }
	]);
	chooseMoot('pilot', 'homelab-pilot');
	setPageUrl('/dashboard/conversations');
	setPageData({ user: { username: 'alice' } });
	vi.stubGlobal('fetch', vi.fn(serve));
});
afterEach(() => vi.unstubAllGlobals());

describe('choosing another Moot', () => {
	it("never lists the last Moot's conversations while the new list is on its way", async () => {
		holdShell = true;
		const { container } = render(Page);
		await waitFor(() => expect(titles(container)).toEqual([PILOT_QUESTION]));
		chooseMoot('shell', 'homelab-shell');
		await waitFor(() => expect(titles(container)).toEqual([]));
		expect(bubbles(container)).not.toContain(PILOT_QUESTION);
		answerShell(json(listed('c-shell', SHELL_QUESTION)));
		await waitFor(() => expect(titles(container)).toEqual([SHELL_QUESTION]));
		await waitFor(() => expect(bubbles(container)).toContain(SHELL_QUESTION));
		expect(bubbles(container)).not.toContain(PILOT_QUESTION);
	});

	it('closes an open conversation of the last Moot that the live feed still holds', async () => {
		pilotThreadOnFeed();
		setPageUrl('/dashboard/conversations?conversation=c-live');
		const { container } = render(Page);
		await waitFor(() => expect(bubbles(container)).toContain('Live pilot question?'));
		chooseMoot('shell', 'homelab-shell');
		await waitFor(() => expect(bubbles(container)).toContain(SHELL_QUESTION));
		expect(bubbles(container)).not.toContain('Live pilot question?');
		expect(titles(container)).toEqual([SHELL_QUESTION]);
		expect(page.url.search).not.toContain('c-live');
	});

	it('does not show a question asked of the last Moot under the new one', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(titles(container)).toEqual([PILOT_QUESTION]));
		await fireEvent.click(screen.getByRole('button', { name: 'New conversation' }));
		await fireEvent.input(await screen.findByLabelText('Your question'), { target: { value: 'Asked of pilot?' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Ask' }));
		await waitFor(() => expect(bubbles(container)).toContain('Asked of pilot?'));
		chooseMoot('shell', 'homelab-shell');
		await waitFor(() => expect(titles(container)).toEqual([SHELL_QUESTION]));
		await waitFor(() => expect(bubbles(container)).toContain(SHELL_QUESTION));
		expect(bubbles(container)).not.toContain('Asked of pilot?');
	});

	it('files a question the last Moot takes late under that Moot, not the new one', async () => {
		holdAsk = true;
		const { container } = render(Page);
		await waitFor(() => expect(titles(container)).toEqual([PILOT_QUESTION]));
		await fireEvent.click(screen.getByRole('button', { name: 'New conversation' }));
		await fireEvent.input(await screen.findByLabelText('Your question'), { target: { value: 'Taken late?' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Ask' }));
		chooseMoot('shell', 'homelab-shell');
		await waitFor(() => expect(titles(container)).toEqual([SHELL_QUESTION]));
		answerAsk(json({ conversationId: 'c-late', requestedAt: AT }));
		await waitFor(() => expect(vi.mocked(fetch).mock.calls.filter((c) => c[0] === SHELL_LIST).length).toBeGreaterThan(1));
		expect(titles(container)).toEqual([SHELL_QUESTION]);
		expect(bubbles(container)).not.toContain('Taken late?');
		expect(page.url.search).not.toContain('c-late');
		chooseMoot('pilot', 'homelab-pilot');
		await waitFor(() => expect(titles(container)).toContain('Taken late?'));
	});

	it('does not open a linked thread that arrives after the person chose another Moot', async () => {
		holdShell = true;
		setPageUrl('/dashboard/conversations?conversation=c-live');
		const { container } = render(Page);
		await waitFor(() => expect(titles(container)).toEqual([PILOT_QUESTION]));
		chooseMoot('shell', 'homelab-shell');
		await waitFor(() => expect(titles(container)).toEqual([]));
		pilotThreadOnFeed();
		await tick();
		expect(bubbles(container)).not.toContain('Live pilot question?');
		answerShell(json(listed('c-shell', SHELL_QUESTION)));
		await waitFor(() => expect(bubbles(container)).toContain(SHELL_QUESTION));
		expect(bubbles(container)).not.toContain('Live pilot question?');
		expect(page.url.search).not.toContain('c-live');
	});

	it('keeps a linked conversation open when the person chooses the Moot it belongs to', async () => {
		pilotThreadOnFeed();
		chooseMoot('shell', 'homelab-shell');
		setPageUrl('/dashboard/conversations?conversation=c-live');
		const { container } = render(Page);
		await waitFor(() => expect(bubbles(container)).toContain('Live pilot question?'));
		chooseMoot('pilot', 'homelab-pilot');
		await waitFor(() => expect(titles(container)).toContain('Live pilot question?'));
		expect(bubbles(container)).toContain('Live pilot question?');
		expect(page.url.search).toContain('c-live');
	});
});
