import { fireEvent, render, screen } from '@testing-library/svelte';
import { createRawSnippet } from 'svelte';
import { describe, expect, it, vi } from 'vitest';
import FilterBar from './FilterBar.svelte';
import { NO_FILTER } from '#lib/conversation-filter.js';

const base = () => ({ filter: NO_FILTER, signedIn: true, loaded: 3, onchange: vi.fn() });

const range = () => screen.getByLabelText<HTMLSelectElement>('Time range');

const openFilters = () => fireEvent.click(screen.getByRole('button', { name: /^Filters/ }));

describe('the Filters toggle', () => {
	it('is collapsed by default: search shows, the status, Mine and range controls do not', () => {
		render(FilterBar, base());
		expect(screen.getByRole('button', { name: 'Filters' }).getAttribute('aria-expanded')).toBe('false');
		expect(screen.queryByLabelText('Status')).toBeNull();
		expect(screen.queryByLabelText('Time range')).toBeNull();
		expect(screen.getByRole('searchbox')).toBeTruthy();
	});

	it('opens and closes the controls', async () => {
		render(FilterBar, base());
		await openFilters();
		expect(screen.getByLabelText('Status')).toBeTruthy();
		await openFilters();
		expect(screen.queryByLabelText('Status')).toBeNull();
	});

	it('shows no count with nothing set, and the count when filters are set, while collapsed', () => {
		const none = render(FilterBar, base());
		expect(screen.getByRole('button', { name: 'Filters' })).toBeTruthy();
		none.unmount();
		render(FilterBar, { ...base(), filter: { ...NO_FILTER, mine: true, status: 'failed' as const, q: 'gpu' } });
		expect(screen.getByRole('button', { name: 'Filters (2)' })).toBeTruthy();
	});

	it('counts the page\'s own view and shows it only when open', async () => {
		const extra = createRawSnippet(() => ({ render: () => '<span>the extra view</span>' }));
		render(FilterBar, { ...base(), extra, extraCount: 1 });
		expect(screen.getByRole('button', { name: 'Filters (1)' })).toBeTruthy();
		expect(screen.queryByText('the extra view')).toBeNull();
		await openFilters();
		expect(screen.getByText('the extra view')).toBeTruthy();
	});
});

const mount = async (props: Parameters<typeof render<typeof FilterBar>>[1]) => {
	const rendered = render(FilterBar, props);
	await openFilters();
	return rendered;
};

describe('the pinned note', () => {
	const pinned = createRawSnippet(() => ({ render: () => '<span>Reason shown</span>' }));

	it('shows while the filters are collapsed and while they are open', async () => {
		render(FilterBar, { ...base(), pinned });
		expect(screen.getByText('Reason shown')).toBeTruthy();
		await openFilters();
		expect(screen.getByText('Reason shown')).toBeTruthy();
	});

	it('shows nothing when there is none', () => {
		render(FilterBar, base());
		expect(screen.queryByText('Reason shown')).toBeNull();
	});
});

describe('FilterBar', () => {

	it('keeps search, status, Mine and one time dropdown in two rows, with no bare date boxes', async () => {
		const { container } = await mount(base());
		expect(container.querySelectorAll('input[type="date"], input[type="datetime-local"]')).toHaveLength(0);
		expect(range()).toBeTruthy();
		expect(screen.getByLabelText('Status')).toBeTruthy();
		expect(screen.getByLabelText(/Mine/)).toBeTruthy();
		expect(container.querySelectorAll('.search-row, .row')).toHaveLength(2);
	});

	it('lists the ranges in order, Anytime first and Custom last', async () => {
		await mount(base());
		expect([...range().options].map((o) => o.textContent)).toEqual([
			'Anytime', 'Last 10 minutes', 'Last hour', 'Last 6 hours', 'Today', 'Last 24 hours', 'Last 3 days', 'This week', 'This month', 'Last 3 months', 'Custom...'
		]);
	});

	it('shows the range that is set and sets another, clearing any custom days', async () => {
		const props = { ...base(), filter: { ...NO_FILTER, range: '24h' as const } };
		await mount(props);
		expect(range().value).toBe('24h');
		await fireEvent.change(range(), { target: { value: '1h' } });
		expect(props.onchange).toHaveBeenCalledWith(expect.objectContaining({ range: '1h', from: null, to: null }));
	});

	it('Custom opens From and To date-and-time inputs and sets them', async () => {
		const props = base();
		await mount(props);
		await fireEvent.change(range(), { target: { value: 'custom' } });
		expect(screen.getByRole('group', { name: 'Custom time range' })).toBeTruthy();
		expect(props.onchange).toHaveBeenCalledWith(expect.objectContaining({ range: 'custom' }));
		const from = screen.getByLabelText<HTMLInputElement>('From');
		expect(from.type).toBe('datetime-local');
		expect(screen.getByLabelText<HTMLInputElement>('To').type).toBe('datetime-local');
		await fireEvent.change(from, { target: { value: '2026-11-01T09:30' } });
		expect(props.onchange).toHaveBeenLastCalledWith(expect.objectContaining({ range: 'custom', from: '2026-11-01T09:30' }));
	});

	it('says the custom range that is set on a button that reopens the inputs', async () => {
		await mount({ ...base(), filter: { ...NO_FILTER, range: 'custom', from: '2026-11-01T09:00', to: '2026-11-21T17:30' } });
		const button = screen.getByRole('button', { name: 'Nov 1, 09:00 to Nov 21, 17:30' });
		expect(screen.queryByLabelText('From')).toBeNull();
		await fireEvent.click(button);
		expect((screen.getByLabelText<HTMLInputElement>('From')).value).toBe('2026-11-01T09:00');
	});

	it('closes the custom inputs on Escape and on a click elsewhere', async () => {
		await mount({ ...base(), filter: { ...NO_FILTER, range: 'custom', from: '2026-11-01T09:00' } });
		await fireEvent.click(screen.getByRole('button', { name: /^From Nov 1/ }));
		await fireEvent.keyDown(window, { key: 'Escape' });
		expect(screen.queryByLabelText('From')).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: /^From Nov 1/ }));
		await fireEvent.click(document.body);
		expect(screen.queryByLabelText('From')).toBeNull();
	});

	it('shows a chip for the time range that removes it to Anytime', async () => {
		const props = { ...base(), filter: { ...NO_FILTER, range: '6h' as const } };
		await mount(props);
		await fireEvent.click(screen.getByRole('button', { name: 'Remove filter Last 6 hours' }));
		expect(props.onchange).toHaveBeenCalledWith(expect.objectContaining({ range: 'any' }));
	});

	it('gives Mine a short tooltip and nothing else in the bar a tooltip', async () => {
		await mount(base());
		const mine = screen.getByText('Mine').closest('label') as HTMLElement;
		expect(document.getElementById(mine.getAttribute('aria-describedby') ?? '')?.textContent).toBe('Only conversations you started');
		expect(screen.getAllByRole('tooltip', { hidden: true })).toHaveLength(1);
	});
});
