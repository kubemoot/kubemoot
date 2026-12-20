import { fireEvent, render, screen } from '@testing-library/svelte';
import { describe, expect, it, vi } from 'vitest';
import EveryoneBar from './EveryoneBar.svelte';

function mount(reason: string | null = null) {
	const onapply = vi.fn();
	const onclear = vi.fn();
	render(EveryoneBar, { props: { reason, onapply, onclear } });
	return { onapply, onclear };
}

describe("the Everyone's conversations control", () => {
	it("offers Everyone's conversations, and asks for a reason before it shows anything", async () => {
		const { onapply } = mount();
		await fireEvent.click(screen.getByRole('button', { name: "Everyone's conversations" }));
		expect(screen.getByLabelText(/Reason/)).toBeTruthy();
		expect(onapply).not.toHaveBeenCalled();
	});

	it('refuses an empty reason and a blank one, and does not apply', async () => {
		const { onapply } = mount();
		await fireEvent.click(screen.getByRole('button', { name: "Everyone's conversations" }));
		await fireEvent.click(screen.getByRole('button', { name: "Show everyone's conversations" }));
		expect(screen.getByRole('alert').textContent).toContain('1 to 200');
		await fireEvent.input(screen.getByLabelText(/Reason/), { target: { value: '   ' } });
		await fireEvent.click(screen.getByRole('button', { name: "Show everyone's conversations" }));
		expect(onapply).not.toHaveBeenCalled();
	});

	it('applies the trimmed reason', async () => {
		const { onapply } = mount();
		await fireEvent.click(screen.getByRole('button', { name: "Everyone's conversations" }));
		await fireEvent.input(screen.getByLabelText(/Reason/), { target: { value: '  checking a stuck run ' } });
		await fireEvent.click(screen.getByRole('button', { name: "Show everyone's conversations" }));
		expect(onapply).toHaveBeenCalledWith('checking a stuck run');
	});

	it('cancels back to the offer', async () => {
		mount();
		await fireEvent.click(screen.getByRole('button', { name: "Everyone's conversations" }));
		await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
		expect(screen.getByRole('button', { name: "Everyone's conversations" })).toBeTruthy();
	});

	it('says what is shown and why while open, and goes back to mine', async () => {
		const { onclear } = mount('checking a stuck run');
		expect(screen.getByText(/Every caller's conversations. Reason: checking a stuck run/)).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: 'Back to mine' }));
		expect(onclear).toHaveBeenCalled();
	});
});
