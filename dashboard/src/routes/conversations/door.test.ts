// The Conversations page as the door's list and turns feed it: what a person with rights in one
// namespace sees, a namespace with no Moot, the audited cross-person view and a refusal.
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { crewDirectory, mootDirectory } from '#lib/stores/crews.js';
import { crew } from '#lib/stores/selection.js';
import { namespace } from '#lib/stores/namespace.js';
import { setPageData, setPageUrl } from '../../../vitest-mocks/app-state.svelte';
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

const own = (...items: object[]) => ({ conversations: items });
const entry = (id: string, question: string, over: object = {}) => ({ conversationId: id, question, startedAt: '2026-12-02T10:00:00Z', lastTurnAt: '2026-12-02T10:05:00Z', turns: 1, ...over });
const titles = (container: HTMLElement) => [...container.querySelectorAll('.card .query')].map((e) => e.textContent?.trim());

beforeAll(() => {
	vi.useFakeTimers({ toFake: ['Date'] });
	vi.setSystemTime(new Date(NOW));
	vi.stubGlobal('EventSource', class { close() {} addEventListener() {} onmessage = null; onerror = null; onopen = null; });
});

beforeEach(() => {
	crewDirectory.set([{ namespace: 'team-guide', crew: 'guide', displayName: 'Guide' }]);
	mootDirectory.set([{ namespace: 'team-guide', noMoot: false, canListAll: false }]);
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

describe('a namespace with no Moot', () => {
	it("is listed and read the same way: the chosen crew's list", async () => {
		mootDirectory.set([{ namespace: 'team-guide', noMoot: true, canListAll: false }]);
		door.own = own(entry('c-1', 'On defaults?'));
		const { container } = render(Page);
		await waitFor(() => expect(titles(container)).toEqual(['On defaults?']));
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
		expect(screen.queryByRole('button', { name: 'All callers' })).toBeNull();
	});

	it('is offered with the right, asks for a reason, lists every caller with each owner, and sends the reason', async () => {
		mootDirectory.set([{ namespace: 'team-guide', noMoot: false, canListAll: true }]);
		door.own = own(entry('c-mine', 'Mine?'));
		door.all = own(entry('c-mine', 'Mine?', { owner: 'aaaa1111' }), entry('c-other', 'Someone else asked?', { owner: 'bbbb2222' }));
		const { container } = render(Page);
		await fireEvent.click(await screen.findByRole('button', { name: 'All callers' }));
		await fireEvent.input(screen.getByLabelText(/Reason/), { target: { value: 'checking a stuck run' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Show all callers' }));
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
		mootDirectory.set([{ namespace: 'team-guide', noMoot: false, canListAll: true }]);
		render(Page);
		await fireEvent.click(await screen.findByRole('button', { name: 'All callers' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Show all callers' }));
		expect(screen.getByRole('alert').textContent).toContain('1 to 200');
		expect(calls.some((c) => c.url.includes('all=true'))).toBe(false);
	});

	it("shows the door's refusal when the person lacks the right the dashboard thought they held", async () => {
		mootDirectory.set([{ namespace: 'team-guide', noMoot: false, canListAll: true }]);
		door.allStatus = 404;
		door.all = { error: 'Not found, or not yours' };
		render(Page);
		await fireEvent.click(await screen.findByRole('button', { name: 'All callers' }));
		await fireEvent.input(screen.getByLabelText(/Reason/), { target: { value: 'why' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Show all callers' }));
		await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('Not found'));
	});
});

describe('the cross-person view and the crew', () => {
	it('ends when another crew is chosen, and asks for a reason again on return', async () => {
		crewDirectory.set([
			{ namespace: 'team-guide', crew: 'guide', displayName: 'Guide' },
			{ namespace: 'team-guide', crew: 'other', displayName: 'Other' }
		]);
		mootDirectory.set([{ namespace: 'team-guide', noMoot: false, canListAll: true }]);
		render(Page);
		await fireEvent.click(await screen.findByRole('button', { name: 'All callers' }));
		await fireEvent.input(screen.getByLabelText(/Reason/), { target: { value: 'checking' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Show all callers' }));
		await screen.findByText(/Reason: checking/);
		crew.set('other');
		await waitFor(() => expect(screen.queryByText(/Reason: checking/)).toBeNull());
		crew.set('guide');
		expect(await screen.findByRole('button', { name: 'All callers' })).toBeTruthy();
	});
});
