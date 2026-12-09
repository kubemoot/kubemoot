import { fireEvent, render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import CrewContextTotals from './CrewContextTotals.svelte';

describe('CrewContextTotals', () => {
	it('shows the summed characters and how many agents they cover', () => {
		const { container } = render(CrewContextTotals, {
			props: { context: { promptChars: 5000, toolChars: 15000, reportingAgents: 2 }, agentCount: 3 }
		});
		const text = container.textContent ?? '';
		expect(text).toContain('5,000 prompt chars');
		expect(text).toContain('15,000 tool chars');
		expect(text).toContain('2 of 3 agents reporting');
	});

	it('says no agent has reported instead of showing zeros', () => {
		const { container } = render(CrewContextTotals, { props: { agentCount: 3 } });
		expect(container.textContent).toContain('No agent has reported its context.');
		expect(container.textContent).not.toMatch(/\d/);
	});

	it('explains the figures behind an (i) button, not a tooltip', async () => {
		render(CrewContextTotals, { props: {} });
		await fireEvent.click(screen.getByRole('button', { name: 'About context' }));
		const dialog = screen.getByRole('dialog', { name: 'About context' });
		expect(dialog.textContent).toContain('never estimated');
		expect(document.querySelector('[title]')).toBeNull();
	});
});
