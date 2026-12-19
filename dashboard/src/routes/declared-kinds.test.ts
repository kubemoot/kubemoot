import { render, screen, waitFor } from '@testing-library/svelte';
import type { Component } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { page, setPageUrl } from '../../vitest-mocks/app-state.svelte.js';

// The first page a test opens loads the shared component barrels, a cold transform of most of the dashboard that
// took 1.7 s alone and over the 5 s limit while docker and kind were busy. Loading them here, at collection time,
// keeps that cost out of the first test: the tests then measure the page, not the import.
import '#lib/components/common/index.js';
import '#lib/components/layout/index.js';
import '#lib/components/resources/index.js';

// The pages of the kinds that had none (and the archetype pages): each list loads its kind and links to the
// detail page, each detail page shows what the kind declares, and what a person wrote into a field is shown as
// text, never run.

const lists = import.meta.glob<{ default: Component }>('./*/+page.svelte');
const details = import.meta.glob<{ default: Component }>('./*/[[]name[]]/+page.svelte');

const KINDS = [
	['skills', 'Skill'],
	['notificationsinks', 'NotificationSink'],
	['busaccesses', 'BusAccess'],
	['crewschedulingpolicies', 'CrewSchedulingPolicy'],
	['recruitments', 'Recruitment'],
	['crewarchetypes', 'CrewArchetype'],
	['mootarchetypes', 'MootArchetype']
] as const;

const object = (kind: string, spec: object = {}, status: object = {}) => ({
	apiVersion: 'kubemoot.ai/v1alpha1',
	kind,
	metadata: { name: 'demo', namespace: 'kubemoot' },
	spec,
	status
});

const answer = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } });

function serve(routes: Record<string, unknown>) {
	vi.stubGlobal(
		'fetch',
		vi.fn(async (input: string) => {
			const path = String(input).split('?')[0];
			const hit = Object.keys(routes).find((p) => path === p);
			return hit ? answer(routes[hit]) : answer({ items: [] });
		})
	);
}

beforeEach(() => {
	vi.stubGlobal('EventSource', class { addEventListener() {} close() {} });
});
afterEach(() => vi.unstubAllGlobals());

async function open(dir: string, sub: 'list' | 'detail', route: string) {
	const load = (sub === 'list' ? lists : details)[sub === 'list' ? `./${dir}/+page.svelte` : `./${dir}/[name]/+page.svelte`];
	expect(load, `no ${sub} page for ${dir}`).toBeTruthy();
	setPageUrl(route);
	page.params = { name: 'demo' };
	return render((await load()).default);
}

describe.each(KINDS)('the %s list page', (plural, kind) => {
	it('lists the kind from its API and links each card to its page', async () => {
		serve({ [`/api/kubemoot/${plural}`]: { items: [object(kind)] } });
		await open(plural, 'list', `/${plural}`);
		const name = await screen.findByText('demo');
		expect(name.closest('a')?.getAttribute('href')).toMatch(new RegExp(`^/${plural}/demo`));
	});

	it('says plainly when there is none, and in a line when one appears', async () => {
		serve({});
		await open(plural, 'list', `/${plural}`);
		await waitFor(() => expect(document.body.textContent).toMatch(/No .* found.* (appears|installs)/));
	});

	it('says the refusal when the person may not list it, never an empty list', async () => {
		vi.stubGlobal('fetch', vi.fn(async () => answer({ error: 'You do not have permission to see this.' }, 403)));
		await open(plural, 'list', `/${plural}`);
		await waitFor(() => expect(document.body.textContent).toContain('You do not have permission'));
		expect(document.body.textContent).not.toMatch(/No .* found/);
	});
});

describe('a detail page that cannot read its kind', () => {
	it.each(KINDS)('%s says why', async (plural) => {
		vi.stubGlobal('fetch', vi.fn(async () => answer({ error: 'The thing was not found' }, 404)));
		await open(plural, 'detail', `/${plural}/demo?namespace=kubemoot`);
		await waitFor(() => expect(document.body.textContent).toContain('The thing was not found'));
	});
});

describe('the Skill page', () => {
	const skill = object('Skill', { description: 'Reads nodes', order: 2, content: '# Steps\n\n- first\n\n<script>window.pwned = 1</script>\n\n[bad](javascript:alert(1))' }, { conditions: [{ type: 'Ready', status: 'True', reason: 'Ok', message: 'all good', lastTransitionTime: '' }] });

	it('shows the content as markdown and the conditions', async () => {
		serve({ '/api/kubemoot/skills/demo': skill });
		const { container } = await open('skills', 'detail', '/skills/demo?namespace=kubemoot');
		await waitFor(() => expect(container.querySelector('.markdown h1')?.textContent).toBe('Steps'));
		expect(container.querySelector('.markdown li')?.textContent).toBe('first');
		expect(screen.getByText('all good')).toBeTruthy();
	});

	it('shows raw HTML in the content as text and drops an unsafe link', async () => {
		serve({ '/api/kubemoot/skills/demo': skill });
		const { container } = await open('skills', 'detail', '/skills/demo?namespace=kubemoot');
		await waitFor(() => expect(container.querySelector('.markdown')).toBeTruthy());
		expect(container.querySelector('.markdown script')).toBeNull();
		expect((window as unknown as { pwned?: number }).pwned).toBeUndefined();
		expect(container.querySelector('.markdown a[href^="javascript"]')).toBeNull();
		expect(container.querySelector('.markdown')?.textContent).toContain('<script>');
	});
});

describe('the Recruitment page', () => {
	it('shows the phase and that the conversation ended', async () => {
		serve({ '/api/kubemoot/recruitments/demo': object('Recruitment', { moot: 'pilot', crew: 'main', scope: 'agent', purpose: 'a second opinion' }, { phase: 'Retired', conversationEnded: true, agents: ['helper'] }) });
		await open('recruitments', 'detail', '/recruitments/demo?namespace=kubemoot');
		await screen.findByText('a second opinion');
		expect(screen.getAllByText('Retired').length).toBeGreaterThan(0);
		expect(document.body.textContent).toContain('the recruits are retired');
		expect(screen.getByText('helper')).toBeTruthy();
	});

	it('shows the conversation ended on the list card', async () => {
		serve({ '/api/kubemoot/recruitments': { items: [object('Recruitment', { crew: 'main', scope: 'crew' }, { phase: 'Ready', conversationEnded: false })] } });
		await open('recruitments', 'list', '/recruitments');
		await screen.findByText('Conversation ended');
		expect(screen.getByText('No')).toBeTruthy();
	});
});

describe('the NotificationSink page', () => {
	it('shows the webhook without its token and the header names without their values', async () => {
		serve({ '/api/kubemoot/notificationsinks/demo': object('NotificationSink', { webhook: { url: 'https://hooks.example.com/x?token=SECRET', headers: [{ name: 'Authorization', value: 'Bearer SECRET2' }] } }, { ready: true, totalDispatched: 3 }) });
		const { container } = await open('notificationsinks', 'detail', '/notificationsinks/demo?namespace=kubemoot');
		await screen.findByText('https://hooks.example.com/x');
		expect(screen.getByText('Authorization')).toBeTruthy();
		expect(container.textContent).not.toContain('SECRET');
	});
});

describe('the CrewArchetype page', () => {
	const archetype = object(
		'CrewArchetype',
		{
			description: 'Sociocracy consent.',
			roles: [{ name: 'coordinator', description: 'Settles the turn' }],
			phases: [{ name: 'triaging', role: 'gatekeeping', description: 'Probe who joins' }, { name: 'evaluating' }],
			signals: [{ name: 'agree', meaning: 'Your finding stands' }, { name: 'concern', meaning: 'Doubt', addressed: true, startsRecheck: true, terminal: false }],
			recheck: { maxRounds: 2 },
			review: { convene: 'domain', order: 'generalistsFirst' },
			ratify: { enabled: true, maxRounds: 2 },
			stateMachine: { initial: 'triaging', transitions: [{ from: 'triaging', to: 'evaluating', on: 'all-triaged' }] }
		},
		{
			valid: true,
			message: 'valid: 2 phases',
			files: [{ files: ['tone.md'] }, { role: 'coordinator', files: ['ratify.md'] }],
			conditions: [{ type: 'SignalsDeclared', status: 'False', reason: 'UndeclaredSignal', message: 'file x names signal y', lastTransitionTime: '' }]
		}
	);

	beforeEach(() => {
		serve({
			'/api/kubemoot/crewarchetypes/demo': archetype,
			'/api/kubemoot/crews': { items: [{ metadata: { name: 'alpha', namespace: 'team-a' }, spec: {}, status: { archetype: 'demo' } }, { metadata: { name: 'beta', namespace: 'team-b' }, spec: {}, status: { archetype: 'other' } }] }
		});
	});

	it('shows the roles, phases, signals with their kinds, state machine, settings and files by role', async () => {
		const { container } = await open('crewarchetypes', 'detail', '/crewarchetypes/demo');
		await screen.findByText('Sociocracy consent.');
		const text = container.textContent ?? '';
		for (const expected of ['Settles the turn', 'gatekeeping', 'Probe who joins', 'Your finding stands', 'not final, addressed to an agent, starts a recheck', 'all-triaged', 'generalistsFirst', 'tone.md', 'ratify.md', 'Role coordinator', 'Every role']) {
			expect(text, expected).toContain(expected);
		}
	});

	it('shows the SignalsDeclared condition with its reason and message', async () => {
		await open('crewarchetypes', 'detail', '/crewarchetypes/demo');
		await screen.findByText('file x names signal y');
		expect(screen.getByText('SignalsDeclared')).toBeTruthy();
		expect(screen.getByText('False: UndeclaredSignal')).toBeTruthy();
	});

	it('lists the crews that run on it by status.archetype, linked, and no other', async () => {
		await open('crewarchetypes', 'detail', '/crewarchetypes/demo');
		const link = await screen.findByRole('link', { name: 'team-a/alpha' });
		expect(link.getAttribute('href')).toBe('/crews/alpha?namespace=team-a');
		expect(screen.queryByRole('link', { name: 'team-b/beta' })).toBeNull();
	});

	it('says why the crews are not listed when they cannot be read, and still shows the archetype', async () => {
		vi.stubGlobal('fetch', vi.fn(async (input: string) => (String(input).includes('/crews') ? answer({ error: 'You do not have permission to see this.' }, 403) : answer(archetype))));
		await open('crewarchetypes', 'detail', '/crewarchetypes/demo');
		await screen.findByText('Sociocracy consent.');
		await waitFor(() => expect(document.body.textContent).toContain('You do not have permission'));
	});

	it('says what an archetype that declares little means', async () => {
		serve({ '/api/kubemoot/crewarchetypes/demo': object('CrewArchetype', { phases: [{ name: 'only' }] }, { valid: false }) });
		await open('crewarchetypes', 'detail', '/crewarchetypes/demo');
		await screen.findByText('This archetype has no description.');
		expect(document.body.textContent).toContain('declares no roles');
		expect(document.body.textContent).toContain('No state machine is declared');
		expect(document.body.textContent).toContain('No behavior files are resolved');
	});
});

describe('the MootArchetype page', () => {
	beforeEach(() => {
		serve({
			'/api/kubemoot/mootarchetypes/demo': object('MootArchetype', { description: 'How crews of a Moot work together.', recruit: { scope: 'both', maxPerDiscussion: 2 } }, { valid: true, message: 'valid', files: ['b.md', 'a.md'] }),
			'/api/kubemoot/moots': { items: [{ metadata: { name: 'pilot' }, status: { archetype: 'demo' } }, { metadata: { name: 'other' }, status: { archetype: 'x' } }] }
		});
	});

	it('shows the description, recruit limits and files, and the Moots that run on it', async () => {
		await open('mootarchetypes', 'detail', '/mootarchetypes/demo');
		await screen.findByText('How crews of a Moot work together.');
		expect(screen.getByText('Crews may recruit')).toBeTruthy();
		expect(screen.getByText('agents or sub-crews')).toBeTruthy();
		expect(screen.getByText('Recruits per thread (max)')).toBeTruthy();
		const files = [...document.querySelectorAll('.files li')].map((e) => e.textContent);
		expect(files).toEqual(['a.md', 'b.md']);
		const link = await screen.findByRole('link', { name: 'pilot' });
		expect(link.getAttribute('href')).toBe('/moot/pilot');
		expect(screen.queryByRole('link', { name: 'other' })).toBeNull();
	});

	it('says the archetype sets no limit when it has no recruit block', async () => {
		serve({ '/api/kubemoot/mootarchetypes/demo': object('MootArchetype', {}, {}) });
		await open('mootarchetypes', 'detail', '/mootarchetypes/demo');
		await screen.findByText(/limits no requests/);
	});
});

describe('the empty states say when an object appears', () => {
	it('names the cause of a recruitment and of a bus access', async () => {
		serve({});
		const { unmount } = await open('recruitments', 'list', '/recruitments');
		await waitFor(() => expect(document.body.textContent).toContain('A recruitment appears when a crew asks the Moot for an agent or a sub-crew.'));
		unmount();
		await open('busaccesses', 'list', '/busaccesses');
		await waitFor(() => expect(document.body.textContent).toContain('A bus access appears when a BusAccess grants'));
	});
});

describe('a badge that is not good gives its reason', () => {
	it('shows the validation error of a scheduling policy on its card and under its title', async () => {
		const policy = object('CrewSchedulingPolicy', { rules: [] }, { validationError: 'phase(s) not in archetype "panel" vocabulary: debate' });
		serve({ '/api/kubemoot/crewschedulingpolicies': { items: [policy] }, '/api/kubemoot/crewschedulingpolicies/demo': policy });
		const { unmount } = await open('crewschedulingpolicies', 'list', '/crewschedulingpolicies');
		expect(await screen.findByText('phase(s) not in archetype "panel" vocabulary: debate')).toBeTruthy();
		unmount();
		const { container } = await open('crewschedulingpolicies', 'detail', '/crewschedulingpolicies/demo?namespace=kubemoot');
		await waitFor(() => expect(container.querySelector('.reason')?.textContent).toBe('phase(s) not in archetype "panel" vocabulary: debate'));
	});

	it('says what is not reported on a skill that reports nothing', async () => {
		serve({ '/api/kubemoot/skills': { items: [object('Skill')] } });
		await open('skills', 'list', '/skills');
		expect(await screen.findByText('Readiness not reported')).toBeTruthy();
	});

	it('shows no reason beside a good badge', async () => {
		const ok = object('Skill', {}, { ready: true, message: 'fine' });
		serve({ '/api/kubemoot/skills': { items: [ok] } });
		await open('skills', 'list', '/skills');
		await screen.findByText('demo');
		expect(screen.queryByText('fine')).toBeNull();
	});
});

describe('the list cards of the archetypes and recruitments', () => {
	it('lists the role names of a crew archetype', async () => {
		serve({ '/api/kubemoot/crewarchetypes': { items: [object('CrewArchetype', { roles: [{ name: 'coordinator' }, { name: 'tooler' }], phases: [{}], signals: [] }, { valid: true })] } });
		await open('crewarchetypes', 'list', '/crewarchetypes');
		expect(await screen.findByText('coordinator, tooler')).toBeTruthy();
	});

	it('shows the behavior files and the validity message of a Moot archetype', async () => {
		serve({ '/api/kubemoot/mootarchetypes': { items: [object('MootArchetype', { recruit: { scope: 'agent', maxPerDiscussion: 1 } }, { valid: true, files: ['a.md', 'b.md'], message: 'archetype "demo" has 2 files' })] } });
		await open('mootarchetypes', 'list', '/mootarchetypes');
		expect(await screen.findByText('archetype "demo" has 2 files')).toBeTruthy();
		expect(screen.getByText('Behavior files')).toBeTruthy();
		expect(screen.getByText('Crews may recruit')).toBeTruthy();
	});

	it('carries the phase and the reason of a recruitment', async () => {
		serve({ '/api/kubemoot/recruitments': { items: [object('Recruitment', { crew: 'main' }, { phase: 'Retired', reason: 'ThreadSettled' })] } });
		await open('recruitments', 'list', '/recruitments');
		expect(await screen.findByText('ThreadSettled')).toBeTruthy();
		expect(screen.getByText('Reason')).toBeTruthy();
	});
});
