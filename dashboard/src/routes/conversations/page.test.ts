import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { handleMessage } from '#lib/stores/discussions.js';
import { crewDirectory } from '#lib/stores/crews.js';
import { namespace } from '#lib/stores/namespace.js';
import { page, setPageData, setPageUrl } from '../../../vitest-mocks/app-state.svelte';
import { get } from 'svelte/store';
import type { DiscussionMessage } from '#lib/types/kubemoot.js';
import Page from './+page.svelte';


function setPage(address: string, data: Record<string, unknown> = {}) {
	setPageUrl(address);
	setPageData(data);
}

let seq = 0;
function msg(threadId: string, agentName: string, messageType: DiscussionMessage['messageType'], content: string, at: string, over: Partial<DiscussionMessage> = {}): DiscussionMessage {
	seq += 1;
	return { messageId: `m${seq}`, threadId, agentName, messageType, content, channel: 'general', timestamp: `2026-11-21T${at}Z`, ...over };
}

/** A conversation the way the gateway opens it: the crew's coordinator starts the thread with the question. */
function conversation(threadId: string, question: string, answer: string, at: string) {
	const subject = `kubemoot.discuss.crew-demo.demo.general.${threadId}`;
	const meta = { crew: 'demo', conversationId: `c-${threadId}` };
	handleMessage(msg(threadId, 'demo-coordinator', 'thread_start', question, at, { metadata: meta }), subject);
	handleMessage(msg(threadId, 'demo-coordinator', 'synthesis', answer, at.replace(':00', ':09')), subject);
	handleMessage(msg(threadId, 'demo-coordinator', 'thread_close', '', at.replace(':00', ':10')), subject);
}

beforeAll(() => {
	// The default list shows the last 24 hours, so the clock is set to just after the fixed test threads.
	vi.useFakeTimers({ toFake: ['Date'] });
	vi.setSystemTime(new Date('2026-11-21T20:00:00Z'));
	vi.stubGlobal('EventSource', class { close() {} addEventListener() {} onmessage = null; onerror = null; onopen = null; });
	vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, json: async () => ({ items: [], conversations: [], messages: [] }) }));
	conversation('t-ns', 'Which namespace is the pod in?', 'It runs in the default namespace.\n\n1. first\n2. second', '10:00:00');
	conversation('t-smoke', 'Smoke check smoke-1: reply with one short sentence in the namespace', 'ok', '11:00:00');
	conversation('t-gpu', 'What are the two GPU temperatures?', 'They are 33C and 36C.', '12:00:00');
});

beforeEach(() => {
	sessionStorage.clear();
	namespace.set('');
	crewDirectory.set([{ namespace: 'crew-demo', crew: 'demo', displayName: 'Demo' }] as never);
	setPage('/dashboard/conversations', { user: { username: 'alice' } });
});

const titles = (container: HTMLElement) => [...container.querySelectorAll('.card .query')].map((e) => e.textContent?.trim());

describe('the Conversations list', () => {
	it('titles each conversation by its first question, never by the last answer', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(titles(container)).toHaveLength(3));
		expect(titles(container)).toEqual(
			expect.arrayContaining(['Which namespace is the pod in?', 'What are the two GPU temperatures?'])
		);
		expect(titles(container).join(' ')).not.toMatch(/It runs in the default|They are 33C/);
	});

	it('drops the smoke checks for the search "namespace -smoke"', async () => {
		setPage('/dashboard/conversations?q=namespace+-smoke', { user: { username: 'alice' } });
		const { container } = render(Page);
		await waitFor(() => expect(titles(container)).toEqual(['Which namespace is the pod in?']));
	});

	it('hides only the smoke checks for "-smoke" alone', async () => {
		setPage('/dashboard/conversations?q=-smoke', { user: { username: 'alice' } });
		const { container } = render(Page);
		await waitFor(() => expect(titles(container)).toHaveLength(2));
		expect(titles(container).join(' ')).not.toMatch(/Smoke/);
	});

	it('finds a quoted phrase and says so when nothing matches', async () => {
		setPage('/dashboard/conversations?q=%22gpu+temperatures%22', { user: { username: 'alice' } });
		const first = render(Page);
		await waitFor(() => expect(titles(first.container)).toEqual(['What are the two GPU temperatures?']));
		first.unmount();
		setPage('/dashboard/conversations?q=zebra', { user: { username: 'alice' } });
		render(Page);
		expect(await screen.findByText('No conversations match this search.')).toBeTruthy();
	});

	it('has the search help as an (i) that opens on click, not a box of prose', async () => {
		const { container } = render(Page);
		expect(container.textContent).not.toContain('Words must all match');
		await fireEvent.click(screen.getByRole('button', { name: 'About search' }));
		expect(screen.getByRole('dialog').textContent).toContain('Words must all match');
	});
});

describe('an open conversation', () => {
	it('shows the question first, then the answer, with the list inside the bubble', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBe(3));
		const row = [...container.querySelectorAll<HTMLElement>('.card')].find((r) => r.textContent?.includes('namespace is the pod'));
		await fireEvent.click(row as HTMLElement);
		const bubbles = [...container.querySelectorAll('.bubble')];
		expect(bubbles.map((b) => b.className.replace('bubble ', '').trim().split(' ')[0])).toEqual(['you', 'crew']);
		expect(bubbles[0].textContent).toContain('Which namespace is the pod in?');
		expect(bubbles[1].querySelector('.markdown ol')).toBeTruthy();
	});

	it('has one actions menu and no kmoot box, text button or details toggle', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBe(3));
		await fireEvent.click(container.querySelector('.card') as HTMLElement);
		expect(screen.getAllByRole('button', { name: 'Conversation actions' })).toHaveLength(1);
		expect(container.textContent).not.toMatch(/kmoot|from a terminal/i);
		expect(screen.queryByText('Details')).toBeNull();
		expect(screen.queryByRole('link', { name: 'Discussion' })).toBeNull();
		expect(screen.queryByRole('link', { name: 'Download' })).toBeNull();
	});

	it('removes a deleted conversation from the list and shows what was removed', async () => {
		const report = { conversationId: 'c-t-gpu', threads: ['t-gpu'], deleted: { history: 1, discussionMessages: 3 }, kept: ['logs and backups'] };
		vi.stubGlobal('fetch', vi.fn(async (_url: string, init?: RequestInit) => (init?.method === 'DELETE' ? new Response(JSON.stringify(report)) : new Response(JSON.stringify({ conversations: [] })))));
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBe(3));
		await fireEvent.click([...container.querySelectorAll<HTMLElement>('.card')].find((r) => r.textContent?.includes('GPU temperatures')) as HTMLElement);
		await fireEvent.click(screen.getByRole('button', { name: 'Conversation actions' }));
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Delete conversation' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
		expect(await screen.findByText('Conversation deleted')).toBeTruthy();
		expect(screen.getByText('3 discussion messages')).toBeTruthy();
		expect(titles(container).join(' ')).not.toContain('GPU temperatures');
	});
});

describe('the hover icon bars', () => {
	const writeText = vi.fn();
	const openNs = async () => {
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBeGreaterThanOrEqual(2));
		await fireEvent.click([...container.querySelectorAll<HTMLElement>('.card')].find((r) => r.textContent?.includes('namespace is the pod')) as HTMLElement);
		return container;
	};
	beforeEach(() => {
		writeText.mockReset().mockResolvedValue(undefined);
		Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
	});

	it('puts a bar on the question and on the answer, shown only on hover or focus by the page style', async () => {
		const container = await openNs();
		const bubbles = [...container.querySelectorAll('.bubble')];
		expect(bubbles).toHaveLength(2);
		for (const bubble of bubbles) {
			expect(bubble.classList.contains('has-hover-actions')).toBe(true);
			expect(bubble.querySelector('[role="toolbar"][aria-label="Message actions"]')).toBeTruthy();
		}
	});

	it('copies the text of the question and of the answer', async () => {
		const container = await openNs();
		const [question, answer] = [...container.querySelectorAll('.bubble')];
		await fireEvent.click(question.querySelector('button[aria-label="Copy message"]') as HTMLElement);
		await waitFor(() => expect(writeText).toHaveBeenLastCalledWith('Which namespace is the pod in?'));
		await fireEvent.click(answer.querySelector('button[aria-label="Copy message"]') as HTMLElement);
		await waitFor(() => expect(writeText).toHaveBeenLastCalledWith('It runs in the default namespace.\n\n1. first\n2. second'));
	});

	it('offers Edit on the person\'s question only, and it fills the ask field as a follow-up', async () => {
		const container = await openNs();
		const [question, answer] = [...container.querySelectorAll('.bubble')];
		expect(answer.querySelector('button[aria-label="Edit question"]')).toBeNull();
		await fireEvent.click(question.querySelector('button[aria-label="Edit question"]') as HTMLElement);
		const field = await screen.findByLabelText<HTMLTextAreaElement>('Your question');
		await waitFor(() => expect(field.value).toBe('Which namespace is the pod in?'));
		expect(document.activeElement).toBe(field);
	});

	it('offers no Edit to a visitor who is not signed in', async () => {
		setPage('/dashboard/conversations', {});
		const container = await openNs();
		expect(container.querySelector('button[aria-label="Edit question"]')).toBeNull();
		expect(container.querySelector('button[aria-label="Copy message"]')).toBeTruthy();
	});

	it('puts Copy id and Delete on each list row, with names and tooltips', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBeGreaterThanOrEqual(2));
		const row = [...container.querySelectorAll<HTMLElement>('.row')].find((r) => r.textContent?.includes('namespace is the pod')) as HTMLElement;
		expect(row.classList.contains('has-hover-actions')).toBe(true);
		const bar = row.querySelector('[role="toolbar"][aria-label="Row actions"]') as HTMLElement;
		expect([...bar.querySelectorAll('button')].map((b) => b.getAttribute('aria-label'))).toEqual(['Copy id', 'Delete conversation']);
		await fireEvent.click(bar.querySelector('button[aria-label="Copy id"]') as HTMLElement);
		await waitFor(() => expect(writeText).toHaveBeenCalledWith('c-t-ns: Which namespace is the pod in?'));
		expect(row.querySelector('.card.selected')).toBeNull();
	});

	it('offers no row Delete to a visitor who is not signed in', async () => {
		setPage('/dashboard/conversations', {});
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBeGreaterThanOrEqual(2));
		expect(container.querySelector('button[aria-label="Delete conversation"]')).toBeNull();
		expect(container.querySelector('button[aria-label="Copy id"]')).toBeTruthy();
	});

	it('deletes a row\'s conversation after asking, leaving the open one alone', async () => {
		conversation('t-del', 'Delete-me question?', 'Delete-me answer.', '09:00:00');
		const report = { conversationId: 'c-t-del', threads: ['t-del'], deleted: { history: 1 }, kept: [] };
		const fetchMock = vi.fn(async (_url: string, init?: RequestInit) => (init?.method === 'DELETE' ? new Response(JSON.stringify(report)) : new Response(JSON.stringify({ conversations: [] }))));
		vi.stubGlobal('fetch', fetchMock);
		const container = await openNs();
		const row = [...container.querySelectorAll<HTMLElement>('.row')].find((r) => r.textContent?.includes('Delete-me question')) as HTMLElement;
		await fireEvent.click(row.querySelector('button[aria-label="Delete conversation"]') as HTMLElement);
		const dialog = screen.getByRole('alertdialog');
		expect(dialog.textContent).toContain('Delete-me question?');
		expect(fetchMock.mock.calls.some(([, init]) => init?.method === 'DELETE')).toBe(false);
		await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
		await waitFor(() => expect(titles(container).join(' ')).not.toContain('Delete-me'));
		expect(container.querySelectorAll('.bubble')).toHaveLength(2);
		expect(screen.queryByText('Conversation deleted')).toBeNull();
		expect(fetchMock).toHaveBeenCalledWith(expect.stringContaining('/c-t-del'), expect.objectContaining({ method: 'DELETE' }));
	});
});

describe('starting a conversation', () => {
	it('offers New conversation with the question field and no terminal hint', async () => {
		namespace.set('crew-demo');
		const { container } = render(Page);
		await fireEvent.click(screen.getByRole('button', { name: 'New conversation' }));
		expect(await screen.findByRole('heading', { name: 'Ask the Demo crew' })).toBeTruthy();
		expect(screen.getByLabelText('Your question')).toBeTruthy();
		expect(container.textContent).not.toMatch(/kmoot|terminal/i);
	});

	it('says there is no crew to ask when none is chosen (a person who may read no Moot)', async () => {
		render(Page);
		await fireEvent.click(screen.getByRole('button', { name: 'New conversation' }));
		expect(await screen.findByText(/There is no crew to ask/)).toBeTruthy();
	});

	it('shows no ask field and no New conversation button to a visitor who is not signed in', () => {
		setPage('/dashboard/conversations?q=matches-nothing', {});
		render(Page);
		expect(screen.queryByRole('button', { name: 'New conversation' })).toBeNull();
		expect(screen.queryByLabelText('Your question')).toBeNull();
		expect(screen.getByText('Sign in to ask the crew.')).toBeTruthy();
	});
});

describe('the new-conversation screen', () => {
	it('centres the question box under the crew heading, says it starts a conversation, and keeps the old hint away', async () => {
		namespace.set('crew-demo');
		setPage('/dashboard/conversations?q=matches-nothing', { user: { username: 'alice' } });
		const { container } = render(Page);
		expect(await screen.findByRole('heading', { name: 'Ask the Demo crew' })).toBeTruthy();
		expect(screen.getByText('Your question starts a new conversation.')).toBeTruthy();
		expect(container.querySelector('.conversation.centred .ask-bar.centred')).toBeTruthy();
		expect(container.textContent).not.toContain('Select a conversation');
		expect(container.textContent).not.toContain('+ New');
		expect(screen.getByLabelText<HTMLTextAreaElement>('Your question').rows).toBeGreaterThan(1);
		// The heading names the field, and landing on the page does not move the cursor into it.
		const heading = screen.getByRole('heading', { name: 'Ask the Demo crew' });
		expect(screen.getByLabelText('Your question').getAttribute('aria-labelledby')).toBe(heading.id);
		expect(document.activeElement).not.toBe(screen.getByLabelText('Your question'));
	});

	it('moves the box to the bottom with the reply placeholder once a conversation is selected', async () => {
		namespace.set('crew-demo');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBeGreaterThanOrEqual(2));
		await fireEvent.click(container.querySelector('.card') as HTMLElement);
		await waitFor(() => expect(container.querySelector('.conversation.centred')).toBeNull());
		expect(screen.queryByText('Your question starts a new conversation.')).toBeNull();
		expect(screen.getByLabelText<HTMLTextAreaElement>('Your question').placeholder).toBe('Reply in this conversation...');
	});

	it('clears the selection and focuses the centred box from New conversation, which has its tooltip', async () => {
		namespace.set('crew-demo');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBeGreaterThanOrEqual(2));
		await fireEvent.click(container.querySelector('.card') as HTMLElement);
		await waitFor(() => expect(container.querySelector('.conversation.centred')).toBeNull());
		const button = screen.getByRole('button', { name: 'New conversation' });
		await fireEvent.click(button);
		await waitFor(() => expect(container.querySelector('.conversation.centred')).toBeTruthy());
		await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText('Your question')));
		await fireEvent.mouseEnter(button);
		await fireEvent.focus(button);
		expect((await screen.findAllByRole('tooltip', { hidden: true })).map((t) => t.textContent)).toContain('Start a new conversation with the crew');
	});
});

describe('the page heading', () => {
	it('has no subtitle line; an (i) beside the title opens the term, the purpose and the time range note', async () => {
		render(Page);
		expect(screen.getByRole('heading', { name: 'Conversations' })).toBeTruthy();
		expect(screen.queryByText("Your questions and the crew's answers.")).toBeNull();
		expect(screen.queryByRole('dialog')).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: 'About Conversations' }));
		const help = screen.getByRole('dialog').textContent ?? '';
		expect(help).toContain('A conversation holds your own questions');
		expect(help).toContain('last 24 hours');
	});

	it('explains Mine with a short tooltip on the checkbox, not in an (i)', async () => {
		render(Page);
		await fireEvent.click(screen.getByRole('button', { name: 'About Conversations' }));
		expect(screen.getByRole('dialog').textContent).not.toMatch(/Mine/);
		await fireEvent.click(screen.getByRole('button', { name: /^Filters/ }));
		expect(screen.queryByRole('button', { name: /About Mine/ })).toBeNull();
		const label = screen.getByText('Mine').closest('label') as HTMLElement;
		expect(document.getElementById(label.getAttribute('aria-describedby') ?? '')?.textContent).toBe('Only conversations you started');
	});
});

describe('a conversation with a follow-up', () => {
	it('is one entry in the list, and opens with both questions and both answers in order', async () => {
		const meta = { crew: 'demo', conversationId: 'c-multi' };
		const subject = (id: string) => `kubemoot.discuss.crew-demo.demo.general.${id}`;
		handleMessage(msg('t-m1', 'demo-coordinator', 'thread_start', 'Zebra first question?', '13:00:00', { metadata: meta }), subject('t-m1'));
		handleMessage(msg('t-m1', 'demo-coordinator', 'synthesis', 'Zebra first answer.', '13:00:20'), subject('t-m1'));
		handleMessage(msg('t-m1', 'demo-coordinator', 'thread_close', '', '13:00:21'), subject('t-m1'));
		handleMessage(msg('t-m2', 'demo-coordinator', 'thread_start', 'Zebra follow-up?', '13:01:00', { metadata: meta }), subject('t-m2'));
		handleMessage(msg('t-m2', 'demo-coordinator', 'synthesis', 'Zebra second answer.', '13:01:20'), subject('t-m2'));
		handleMessage(msg('t-m2', 'demo-coordinator', 'thread_close', '', '13:01:21'), subject('t-m2'));
		setPage('/dashboard/conversations?q=zebra', { user: { username: 'alice' } });
		const { container } = render(Page);
		await waitFor(() => expect(titles(container)).toEqual(['Zebra first question?']));
		await fireEvent.click(container.querySelector('.card') as HTMLElement);
		const bubbles = [...container.querySelectorAll('.bubble')].map((b) => b.textContent?.replaceAll(/\s+/g, ' ').trim());
		expect(bubbles).toHaveLength(4);
		expect(bubbles[0]).toContain('Zebra first question?');
		expect(bubbles[1]).toContain('Zebra first answer.');
		expect(bubbles[2]).toContain('Zebra follow-up?');
		expect(bubbles[3]).toContain('Zebra second answer.');
	});
});


describe('View discussion from a conversation of several turns', () => {
	it('opens the latest turn\'s thread', async () => {
		const meta = { crew: 'demo', conversationId: 'c-link' };
		const subject = (id: string) => `kubemoot.discuss.crew-demo.demo.general.${id}`;
		handleMessage(msg('t-l1', 'demo-coordinator', 'thread_start', 'Quokka first question?', '14:00:00', { metadata: meta }), subject('t-l1'));
		handleMessage(msg('t-l1', 'demo-coordinator', 'thread_close', '', '14:00:21'), subject('t-l1'));
		handleMessage(msg('t-l2', 'demo-coordinator', 'thread_start', 'Quokka follow-up?', '14:01:00', { metadata: meta }), subject('t-l2'));
		handleMessage(msg('t-l2', 'demo-coordinator', 'thread_close', '', '14:01:21'), subject('t-l2'));
		setPage('/dashboard/conversations?q=quokka', { user: { username: 'alice' } });
		const { container } = render(Page);
		await waitFor(() => expect(titles(container)).toEqual(['Quokka first question?']));
		await fireEvent.click(container.querySelector('.card') as HTMLElement);
		await fireEvent.click(screen.getByRole('button', { name: 'Conversation actions' }));
		const href = screen.getByRole('menuitem', { name: 'View discussion' }).getAttribute('href') ?? '';
		const query = new URLSearchParams(href.split('?')[1]);
		expect(query.get('thread')).toBe('t-l2');
	});
});

describe('opening a conversation from the Moot', () => {
	const subject = (id: string) => `kubemoot.discuss.crew-demo.demo.general.${id}`;
	// A filter a person chose is remembered in the browser; each test starts on the default.
	beforeEach(() => localStorage.clear());
	const q = (id: string) => `?conversation=c-${id}&thread=${id}`;

	it('shows a conversation the filter would not list, selected, with a note, and leaves the filter', async () => {
		// Older than the default last 24 hours.
		const meta = { crew: 'demo', conversationId: 'c-t-old' };
		handleMessage(msg('t-old', 'demo-coordinator', 'thread_start', 'Okapi old question?', '10:00:00', { metadata: meta, timestamp: '2026-11-10T10:00:00.000Z' }), subject('t-old'));
		handleMessage(msg('t-old', 'demo-coordinator', 'synthesis', 'Okapi old answer.', '10:00:09', { timestamp: '2026-11-10T10:00:09.000Z' }), subject('t-old'));
		setPage(`/dashboard/conversations${q('t-old')}`, { user: { username: 'alice' } });
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.bubble').length).toBeGreaterThan(0));
		expect(container.textContent).toContain('Okapi old answer.');
		expect(screen.getByText('Outside the current filter')).toBeTruthy();
		expect(page.url.search).not.toContain('range=');
		await fireEvent.click(screen.getByRole('button', { name: 'Show all' }));
		await waitFor(() => expect(screen.queryByText('Outside the current filter')).toBeNull());
		expect(page.url.search).toContain('conversation=c-t-old');
	});

	it('shows no note for a conversation the filter lists', async () => {
		conversation('t-listed', 'Tapir listed question?', 'Tapir listed answer.', '15:00:00');
		setPage(`/dashboard/conversations${q('t-listed')}`, { user: { username: 'alice' } });
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.bubble').length).toBeGreaterThan(0));
		expect(screen.queryByText('Outside the current filter')).toBeNull();
	});
});

describe('the open conversation and the top-bar crew', () => {
	it('leaves the top-bar crew exactly as the person set it, and writes the conversation into the address', async () => {
		namespace.set('crew-demo');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBeGreaterThanOrEqual(2));
		await fireEvent.click([...container.querySelectorAll<HTMLElement>('.card')].find((c) => c.textContent?.includes('namespace is the pod')) as HTMLElement);
		expect(get(namespace)).toBe('crew-demo');
		expect(page.url.search).toContain('conversation=c-t-ns');
	});

	it('opens the conversation a link names, whatever crew the selector shows', async () => {
		namespace.set('some-other-crew');
		setPage('/dashboard/conversations?conversation=c-t-ns', { user: { username: 'alice' } });
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.bubble').length).toBe(2));
		expect(container.querySelector('.bubble.you')?.textContent).toContain('Which namespace is the pod in?');
		expect(get(namespace)).toBe('some-other-crew');
	});

	it('names the crew on each list item and in the header of the open conversation', async () => {
		namespace.set('');
		setPage('/dashboard/conversations?conversation=c-t-ns', { user: { username: 'alice' } });
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.bubble').length).toBe(2));
		const badges = [...container.querySelectorAll('.crew-badge')].map((b) => b.textContent?.trim());
		expect(badges.length).toBeGreaterThan(3);
		expect(badges.every((b) => b === 'Demo')).toBe(true);
	});
});

describe('the list order', () => {
	it('lists conversations newest first, each once', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBeGreaterThanOrEqual(2));
		const known = titles(container).filter((t) => /namespace is the pod|Smoke check smoke-1/.test(t ?? ''));
		expect(known).toEqual(['Smoke check smoke-1: reply with one short sentence in the namespace', 'Which namespace is the pod in?']);
		expect(new Set(titles(container)).size).toBe(titles(container).length);
	});

	it('is the same on every load', async () => {
		const first = render(Page);
		await waitFor(() => expect(first.container.querySelectorAll('.card').length).toBeGreaterThanOrEqual(2));
		const before = titles(first.container);
		first.unmount();
		const second = render(Page);
		await waitFor(() => expect(second.container.querySelectorAll('.card').length).toBe(before.length));
		expect(titles(second.container)).toEqual(before);
	});
});

describe('asking from New conversation', () => {
	const question = 'Is the build green right now?';

	function stubGateway() {
		vi.stubGlobal(
			'fetch',
			vi.fn(async (url: string) => {
				if (url.endsWith('/ask')) return new Response(JSON.stringify({ conversationId: 'c-asked', requestedAt: new Date().toISOString() }));
				if (url.includes('/stream')) return new Response('data: {"type":"phase","agent":"coordinator"}\n\n');
				return new Response(JSON.stringify({ items: [], conversations: [], messages: [] }));
			})
		);
	}

	it('lists the question first at once, opens it, and puts it in the address', async () => {
		stubGateway();
		namespace.set('crew-demo');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBeGreaterThanOrEqual(2));
		await fireEvent.click(screen.getByRole('button', { name: 'New conversation' }));
		await fireEvent.input(await screen.findByLabelText('Your question'), { target: { value: question } });
		await fireEvent.click(screen.getByRole('button', { name: 'Ask' }));

		await waitFor(() => expect(page.url.search).toContain('conversation=c-asked'));
		expect(titles(container)[0]).toBe(question);
		expect(titles(container).filter((t) => t === question)).toHaveLength(1);
		expect(container.querySelector('.card.selected .query')?.textContent).toContain(question);
		expect(container.querySelector('.bubble.you')?.textContent).toContain(question);
		expect(container.querySelector('.waiting')?.textContent).toContain('working on an answer');
	});

	it('keeps it listed once and open when the crew thread arrives on the bus', async () => {
		stubGateway();
		namespace.set('crew-demo');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBeGreaterThanOrEqual(2));
		await fireEvent.click(screen.getByRole('button', { name: 'New conversation' }));
		await fireEvent.input(await screen.findByLabelText('Your question'), { target: { value: 'Second new question?' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Ask' }));
		await waitFor(() => expect(page.url.search).toContain('conversation=c-asked'));

		const subject = 'kubemoot.discuss.crew-demo.demo.general.t-asked';
		handleMessage(msg('t-asked', 'demo-coordinator', 'thread_start', 'Second new question?', '23:59:00', { timestamp: new Date().toISOString(), metadata: { crew: 'demo', conversationId: 'c-asked' } }), subject);
		handleMessage(msg('t-asked', 'demo-coordinator', 'synthesis', 'It is green.', '23:59:30', { timestamp: new Date().toISOString() }), subject);
		await waitFor(() => expect(container.querySelector('.bubble.crew')?.textContent).toContain('It is green.'));
		expect(titles(container).filter((t) => t === 'Second new question?')).toHaveLength(1);
		expect(titles(container)[0]).toBe('Second new question?');
		expect(container.querySelector('.card.selected')).toBeTruthy();
	});
});

const COPIED = 'You: Which namespace is the pod in?\n\nCrew: It runs in the default namespace.\n\n1. first\n2. second';

describe('copying the open conversation', () => {
	it('puts the conversation text on the clipboard from the real menu item', async () => {
		const writeText = vi.fn(async () => undefined);
		Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBeGreaterThanOrEqual(2));
		await fireEvent.click([...container.querySelectorAll<HTMLElement>('.card')].find((c) => c.textContent?.includes('namespace is the pod')) as HTMLElement);
		await fireEvent.click(screen.getByRole('button', { name: 'Conversation actions' }));
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Copy conversation' }));
		expect(writeText).toHaveBeenCalledWith(COPIED);
		expect(await screen.findByText('Conversation copied.')).toBeTruthy();
	});

	it('puts the same text on the clipboard from the header button', async () => {
		const writeText = vi.fn(async () => undefined);
		Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBeGreaterThanOrEqual(2));
		await fireEvent.click([...container.querySelectorAll<HTMLElement>('.card')].find((c) => c.textContent?.includes('namespace is the pod')) as HTMLElement);
		await fireEvent.click(screen.getByRole('button', { name: 'Copy conversation' }));
		expect(writeText).toHaveBeenCalledWith(COPIED);
	});
});

describe('a stand-in for a question just asked', () => {
	it('is dropped once the bus shows the thread, so it cannot linger as a ghost', async () => {
		vi.stubGlobal('fetch', vi.fn(async (url: string) => {
			if (url.endsWith('/ask')) return new Response(JSON.stringify({ conversationId: 'c-ghost', requestedAt: new Date().toISOString() }));
			if (url.includes('/stream')) return new Response('data: {"type":"done"}\n\n');
			return new Response(JSON.stringify({ conversations: [] }));
		}));
		namespace.set('crew-demo');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelectorAll('.card').length).toBeGreaterThanOrEqual(2));
		await fireEvent.click(screen.getByRole('button', { name: 'New conversation' }));
		await fireEvent.input(await screen.findByLabelText('Your question'), { target: { value: 'Ghost question?' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Ask' }));
		await waitFor(() => expect(titles(container)[0]).toBe('Ghost question?'));
		const subject = 'kubemoot.discuss.crew-demo.demo.general.t-ghost';
		handleMessage(msg('t-ghost', 'demo-coordinator', 'thread_start', 'Ghost question?', '23:59:00', { timestamp: new Date().toISOString(), metadata: { crew: 'demo', conversationId: 'c-ghost' } }), subject);
		await waitFor(() => expect(container.querySelector('.card.selected')).toBeTruthy());
		expect(titles(container).filter((t) => t === 'Ghost question?')).toHaveLength(1);
	});
});

describe('the newest conversation opens when nothing is chosen', () => {
	it('selects the newest conversation, shows its turns and highlights its card', async () => {
		namespace.set('crew-demo');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.card.selected')).toBeTruthy());
		const newest = container.querySelector('.card .query')?.textContent;
		expect(container.querySelector('.card.selected .query')?.textContent).toBe(newest);
		expect(container.querySelector('.card.selected')?.getAttribute('aria-current')).toBe('true');
		expect(container.querySelectorAll('.card[aria-current="true"]')).toHaveLength(1);
		await waitFor(() => expect(container.querySelectorAll('.bubble').length).toBeGreaterThan(0));
		expect(container.querySelector('.conversation.centred')).toBeNull();
	});

	it('leaves the choice alone when the address names a conversation', async () => {
		namespace.set('crew-demo');
		setPage('/dashboard/conversations?conversation=c-t-ns', { user: { username: 'alice' } });
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.card.selected .query')?.textContent).toContain('Which namespace is the pod in?'));
	});

	it('the + button opens the empty composer instead, and the newest is not picked again', async () => {
		namespace.set('crew-demo');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.card.selected')).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'New conversation' }));
		await waitFor(() => expect(container.querySelector('.conversation.centred')).toBeTruthy());
		expect(container.querySelector('.card.selected')).toBeNull();
	});

	it('selects nothing when the filter lists nothing', async () => {
		setPage('/dashboard/conversations?q=matches-nothing', { user: { username: 'alice' } });
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.hint')).toBeTruthy());
		expect(container.querySelector('.card.selected')).toBeNull();
	});
});

describe('the new conversation button', () => {
	it('is a compact + icon button beside the title, named New conversation, not a bar in the list', async () => {
		const { container } = render(Page);
		const button = screen.getByRole('button', { name: 'New conversation' });
		expect(container.querySelector('.title')?.contains(button)).toBe(true);
		expect(container.querySelector('.list')?.contains(button)).toBe(false);
		expect(button.textContent?.trim()).toBe('');
		expect(button.querySelector('svg')).toBeTruthy();
	});
});

describe('the filters', () => {
	it('keep search visible and collapse the rest, with a count that says when one is set', async () => {
		setPage('/dashboard/conversations?mine=1&status=closed', { user: { username: 'alice' } });
		render(Page);
		expect(screen.getByRole('searchbox')).toBeTruthy();
		expect(screen.getByRole('button', { name: 'Filters (2)' })).toBeTruthy();
		expect(screen.queryByLabelText('Status')).toBeNull();
	});
});
