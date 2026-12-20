// The Conversations page as the door's list and turns feed it: what a person with rights in one
// namespace sees, the audited cross-person view and a refusal.
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { crewDirectory, mootDirectory } from '#lib/stores/crews.js';
import { crew } from '#lib/stores/selection.js';
import { namespace } from '#lib/stores/namespace.js';
import { setPageData, setPageUrl } from '../../../vitest-mocks/app-state.svelte';
import { EVERYONE_KEY } from '#lib/everyone-view.js';
import Page from './+page.svelte';

const NOW = '2026-12-02T12:00:00Z';
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

interface Door {
	own: unknown;
	all: unknown;
	ownStatus: number;
	allStatus: number;
	turns: unknown;
}

const door: Door = { own: { conversations: [] }, all: { conversations: [] }, ownStatus: 200, allStatus: 200, turns: { turns: [] } };
let calls: { url: string; headers: Record<string, string> }[] = [];

function serve() {
	calls = [];
	vi.stubGlobal(
		'fetch',
		vi.fn(async (url: string, init?: { headers?: Record<string, string> }) => {
			calls.push({ url, headers: init?.headers ?? {} });
			if (url.includes('/turns')) return json(door.turns);
			if (url.includes('/state')) return json({ error: 'no' }, 404);
			if (url.includes('all=true')) return json(door.all, door.allStatus);
			if (url.includes('/conversations')) return json(door.own, door.ownStatus);
			return json({});
		})
	);
}

const openFilters = async () => fireEvent.click(await screen.findByRole('button', { name: /^Filters/ }));
const own = (...items: object[]) => ({ conversations: items });
const entry = (id: string, question: string, over: object = {}) => ({ conversationId: id, question, startedAt: '2026-12-02T10:00:00Z', lastTurnAt: '2026-12-02T10:05:00Z', turns: 1, ...over });
const titles = (container: HTMLElement) => [...container.querySelectorAll('.card .query')].map((e) => e.textContent?.trim());

beforeAll(() => {
	vi.useFakeTimers({ toFake: ['Date'] });
	vi.setSystemTime(new Date(NOW));
	vi.stubGlobal('EventSource', class { close() {} addEventListener() {} onmessage = null; onerror = null; onopen = null; });
});

beforeEach(() => {
	sessionStorage.clear();
	crewDirectory.set([{ namespace: 'team-guide', crew: 'guide', displayName: 'Guide' }]);
	mootDirectory.set([{ name: 'team-guide', namespace: 'team-guide', canListAll: false }]);
	namespace.set('team-guide');
	crew.set('guide');
	setPageUrl('/dashboard/conversations');
	setPageData({ user: { username: 'alice' } });
	Object.assign(door, { own: own(), all: own(), ownStatus: 200, allStatus: 200, turns: { turns: [] } });
	serve();
});
afterEach(() => vi.unstubAllGlobals());

describe('a person with rights in one namespace', () => {
	it("sees the conversation the door lists, named by its first question, with the crew's own list asked", async () => {
		door.own = own(entry('c-1', 'Which pod is failing?'));
		const { container } = render(Page);
		await waitFor(() => expect(titles(container)).toEqual(['Which pod is failing?']));
		expect(container.textContent).not.toContain('Question not loaded yet');
		expect(calls.some((c) => c.url === '/api/gateway/team-guide/guide/conversations')).toBe(true);
	});

	it('lists a conversation that began before the page opened without any bus message', async () => {
		door.own = own(entry('c-old', 'Asked last night?', { startedAt: '2026-12-02T03:00:00Z', lastTurnAt: '2026-12-02T03:01:00Z' }));
		const { container } = render(Page);
		await waitFor(() => expect(titles(container)).toEqual(['Asked last night?']));
	});

	it('keeps only the listed ones for Mine, which is the door list for the chosen crew', async () => {
		door.own = own(entry('c-1', 'Mine one?'));
		setPageUrl('/dashboard/conversations?mine=1');
		const { container } = render(Page);
		await waitFor(() => expect(titles(container)).toEqual(['Mine one?']));
	});

	it('opens a listed conversation by reading its turns through the door, and shows the question and the answer', async () => {
		door.own = own(entry('c-1', 'Which pod is failing?'));
		door.turns = { turns: [{ threadId: 't-1', question: 'Which pod is failing?', state: 'finished', startedAt: '2026-12-02T10:00:00Z', endedAt: '2026-12-02T10:01:00Z', answer: 'The api pod.', stopped: false }] };
		const { container } = render(Page);
		await waitFor(() => expect(titles(container)).toHaveLength(1));
		await fireEvent.click(container.querySelector('.card') as HTMLElement);
		await waitFor(() => expect(container.querySelector('.bubble.crew')?.textContent).toContain('The api pod.'));
		expect(container.querySelector('.bubble.you')?.textContent).toContain('Which pod is failing?');
		expect(calls.some((c) => c.url === '/api/gateway/team-guide/guide/c-1/turns')).toBe(true);
	});
});

describe('the empty states', () => {
	it('say there are no conversations yet, never "with this crew"', async () => {
		setPageUrl('/dashboard/conversations?range=any');
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.hint')?.textContent).toBe('No conversations yet.'));
		expect(container.textContent).not.toContain('with this crew');
	});

	it('say there are none in this time range when the range is why', async () => {
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('.hint')?.textContent).toContain('No conversations in this time range.'));
	});
});

describe('a refusal from the door', () => {
	it("shows the door's words for a 403 and no \"No conversations yet\"", async () => {
		door.ownStatus = 403;
		door.own = { error: 'You do not have permission to use this crew. Ask the cluster administrator for access.' };
		setPageUrl('/dashboard/conversations?range=any');
		const { container } = render(Page);
		await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('permission'));
		expect(container.textContent).not.toContain('No conversations yet');
		expect(titles(container)).toEqual([]);
	});
});

describe('the cross-person view', () => {
	it('is not offered to a person without the right', async () => {
		render(Page);
		await waitFor(() => expect(calls.length).toBeGreaterThan(0));
		expect(screen.queryByRole('button', { name: "Everyone's conversations" })).toBeNull();
	});

	it('is offered with the right, asks for a reason, lists every caller with each owner, and sends the reason', async () => {
		mootDirectory.set([{ name: 'team-guide', namespace: 'team-guide', canListAll: true }]);
		door.own = own(entry('c-mine', 'Mine?'));
		door.all = own(entry('c-mine', 'Mine?', { owner: 'aaaa1111' }), entry('c-other', 'Someone else asked?', { owner: 'bbbb2222' }));
		const { container } = render(Page);
		await openFilters();
		await fireEvent.click(await screen.findByRole('button', { name: "Everyone's conversations" }));
		await fireEvent.input(screen.getByLabelText(/Reason/), { target: { value: 'checking a stuck run' } });
		await fireEvent.click(screen.getByRole('button', { name: "Show everyone's conversations" }));
		await waitFor(() => expect(titles(container)).toContain('Someone else asked?'));
		expect(container.textContent).toContain('Owner bbbb2222');
		const asked = calls.find((c) => c.url.includes('all=true'));
		expect(asked?.headers['Kubemoot-Access-Reason']).toBe('checking a stuck run');
		// the person's own list is never asked the audited way
		expect(calls.filter((c) => !c.url.includes('all=true') && c.headers['Kubemoot-Access-Reason'])).toEqual([]);
	});

	it("shows no owner on the person's own list, even when the door names one", async () => {
		door.own = own(entry('c-mine', 'Mine?', { owner: 'aaaa1111' }));
		const { container } = render(Page);
		await waitFor(() => expect(titles(container)).toEqual(['Mine?']));
		expect(container.textContent).not.toContain('Owner');
	});

	it('asks nothing the audited way until a reason is given', async () => {
		mootDirectory.set([{ name: 'team-guide', namespace: 'team-guide', canListAll: true }]);
		render(Page);
		await openFilters();
		await fireEvent.click(await screen.findByRole('button', { name: "Everyone's conversations" }));
		await fireEvent.click(screen.getByRole('button', { name: "Show everyone's conversations" }));
		expect(screen.getByRole('alert').textContent).toContain('1 to 200');
		expect(calls.some((c) => c.url.includes('all=true'))).toBe(false);
	});

	it("shows the door's refusal when the person lacks the right the dashboard thought they held", async () => {
		mootDirectory.set([{ name: 'team-guide', namespace: 'team-guide', canListAll: true }]);
		door.allStatus = 404;
		door.all = { error: 'Not found, or not yours' };
		render(Page);
		await openFilters();
		await fireEvent.click(await screen.findByRole('button', { name: "Everyone's conversations" }));
		await fireEvent.input(screen.getByLabelText(/Reason/), { target: { value: 'why' } });
		await fireEvent.click(screen.getByRole('button', { name: "Show everyone's conversations" }));
		await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('Not found'));
	});
});

describe('who asked in the cross-person view', () => {
	const turn = { threadId: 't-1', question: 'Whose question?', state: 'finished', startedAt: '2026-12-02T10:00:00Z', endedAt: '2026-12-02T10:01:00Z', answer: 'An answer.', stopped: false };

	async function openEveryone() {
		mootDirectory.set([{ name: 'team-guide', namespace: 'team-guide', canListAll: true }]);
		door.turns = { turns: [turn] };
		const view = render(Page);
		await openFilters();
		await fireEvent.click(await screen.findByRole('button', { name: "Everyone's conversations" }));
		await fireEvent.input(screen.getByLabelText(/Reason/), { target: { value: 'checking' } });
		await fireEvent.click(screen.getByRole('button', { name: "Show everyone's conversations" }));
		return view;
	}

	const youBubble = (container: HTMLElement) => container.querySelector('.bubble.you .who')?.textContent;

	it("names the owner on another caller's question, never You", async () => {
		door.own = own();
		door.all = own(entry('c-other', 'Whose question?', { owner: 'bbbb2222' }));
		const { container } = await openEveryone();
		await waitFor(() => expect(youBubble(container)).toBe('Owner bbbb2222'));
		expect(container.querySelector('.bubble.you')?.textContent).not.toMatch(/\bYou\b/);
	});

	it('keeps You on the signed-in person\'s own conversation', async () => {
		door.own = own(entry('c-mine', 'Whose question?'));
		door.all = own(entry('c-mine', 'Whose question?', { owner: 'aaaa1111' }));
		const { container } = await openEveryone();
		await waitFor(() => expect(youBubble(container)).toBe('You'));
	});

	it('says You when the door names no owner', async () => {
		door.own = own();
		door.all = own(entry('c-x', 'Whose question?'));
		const { container } = await openEveryone();
		await waitFor(() => expect(youBubble(container)).toBe('You'));
	});

	it('counts the view on the Filters toggle while collapsed', async () => {
		door.all = own(entry('c-x', 'Whose question?'));
		await openEveryone();
		await waitFor(() => expect(screen.getByRole('button', { name: 'Filters (1)' })).toBeTruthy());
	});
});

describe('the cross-person view across visits', () => {
	async function open(reason: string) {
		mootDirectory.set([{ name: 'team-guide', namespace: 'team-guide', canListAll: true }]);
		const view = render(Page);
		await openFilters();
		await fireEvent.click(await screen.findByRole('button', { name: "Everyone's conversations" }));
		await fireEvent.input(screen.getByLabelText(/Reason/), { target: { value: reason } });
		await fireEvent.click(screen.getByRole('button', { name: "Show everyone's conversations" }));
		await screen.findByText(new RegExp(`Reason: ${reason}`));
		return view;
	}

	it('stays open when the person leaves the page and comes back, and still sends the reason on every load', async () => {
		const first = await open('audit check');
		expect(sessionStorage.getItem(EVERYONE_KEY)).toContain('audit check');
		first.unmount();
		calls.length = 0;
		render(Page);
		await openFilters();
		await screen.findByText(/Reason: audit check/);
		await waitFor(() => expect(calls.some((c) => c.url.includes('all=true') && c.headers['Kubemoot-Access-Reason'] === 'audit check')).toBe(true));
		expect(calls.filter((c) => c.url.includes('all=true') && c.headers['Kubemoot-Access-Reason'] !== 'audit check')).toEqual([]);
	});

	it('says which reason is open with the filters collapsed and with them open, once', async () => {
		await open('audit check');
		expect(screen.getAllByText(/Reason: audit check/)).toHaveLength(1);
		expect(screen.getByRole('button', { name: 'Back to mine' })).toBeTruthy();
		await openFilters();
		expect(screen.getAllByText(/Reason: audit check/)).toHaveLength(1);
		await fireEvent.click(screen.getByRole('button', { name: 'Filters (1)' }));
		expect(screen.getAllByText(/Reason: audit check/)).toHaveLength(1);
	});

	it('is forgotten by Back to mine', async () => {
		await open('audit check');
		await fireEvent.click(screen.getByRole('button', { name: 'Back to mine' }));
		expect(sessionStorage.getItem(EVERYONE_KEY)).toBeNull();
	});

	it('is forgotten on sign-out and never given to another person', async () => {
		const first = await open('audit check');
		first.unmount();
		setPageData({ user: { username: 'bob' } });
		render(Page);
		await openFilters();
		expect(await screen.findByRole('button', { name: "Everyone's conversations" })).toBeTruthy();
		expect(screen.queryByText(/Reason: audit check/)).toBeNull();
	});

	it('clears the kept view when the visitor is not signed in', async () => {
		sessionStorage.setItem(EVERYONE_KEY, JSON.stringify({ user: 'alice', scope: 'team-guide/guide', reason: 'x' }));
		setPageData({});
		render(Page);
		await waitFor(() => expect(sessionStorage.getItem(EVERYONE_KEY)).toBeNull());
	});

	it('still works when session storage throws', async () => {
		vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
			throw new Error('blocked');
		});
		vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
			throw new Error('blocked');
		});
		await open('no storage');
		expect(screen.getByRole('button', { name: 'Back to mine' })).toBeTruthy();
		vi.restoreAllMocks();
	});
});

describe('the cross-person view and the crew', () => {
	it('ends when another crew is chosen, and asks for a reason again on return', async () => {
		crewDirectory.set([
			{ namespace: 'team-guide', crew: 'guide', displayName: 'Guide' },
			{ namespace: 'team-guide', crew: 'other', displayName: 'Other' }
		]);
		mootDirectory.set([{ name: 'team-guide', namespace: 'team-guide', canListAll: true }]);
		render(Page);
		await openFilters();
		await fireEvent.click(await screen.findByRole('button', { name: "Everyone's conversations" }));
		await fireEvent.input(screen.getByLabelText(/Reason/), { target: { value: 'checking' } });
		await fireEvent.click(screen.getByRole('button', { name: "Show everyone's conversations" }));
		await screen.findByText(/Reason: checking/);
		crew.set('other');
		await waitFor(() => expect(screen.queryByText(/Reason: checking/)).toBeNull());
		crew.set('guide');
		await openFilters();
		await openFilters();
		expect(await screen.findByRole('button', { name: "Everyone's conversations" })).toBeTruthy();
	});
});
