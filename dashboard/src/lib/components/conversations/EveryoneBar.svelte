<script lang="ts">
	// The audited cross-person view of the Conversations list (Everyone's conversations). It is offered only to a person who
	// holds `list` on `crews/conversations` in the namespace; the door checks that right again on
	// every call, and records the reason the person types. Nothing here widens what the door allows.
	import { MAX_REASON_LENGTH, validReason } from '#lib/access-reason.js';

	interface Props {
		/** The reason the cross-person view is open with, or null when the list shows only the person's own. */
		reason: string | null;
		onapply: (reason: string) => void;
		onclear: () => void;
	}

	let { reason, onapply, onclear }: Props = $props();

	let asking = $state(false);
	let draft = $state('');
	let invalid = $state(false);

	function apply(event: Event) {
		event.preventDefault();
		const clean = validReason(draft);
		invalid = clean === undefined;
		if (clean === undefined) return;
		asking = false;
		draft = '';
		onapply(clean);
	}

	function cancel() {
		asking = false;
		invalid = false;
		draft = '';
	}
</script>

<div class="everyone">
	{#if reason !== null}
		<span class="state">Every caller's conversations. Reason: {reason}</span>
		<button type="button" class="link" onclick={onclear}>Back to mine</button>
	{:else if asking}
		<form onsubmit={apply}>
			<label for="everyone-reason">Reason (this read is logged in the audit log)</label>
			<input id="everyone-reason" type="text" bind:value={draft} maxlength={MAX_REASON_LENGTH} autocomplete="off" aria-invalid={invalid} />
			{#if invalid}<p class="invalid" role="alert">A reason of 1 to {MAX_REASON_LENGTH} characters is required.</p>{/if}
			<span class="buttons"><button type="submit" class="go">Show everyone's conversations</button><button type="button" class="link" onclick={cancel}>Cancel</button></span>
		</form>
	{:else}
		<button type="button" class="link" onclick={() => (asking = true)}>Everyone's conversations</button>
	{/if}
</div>

<style>
	.everyone { font-size: 0.75rem; color: var(--color-text-muted); margin-bottom: 0.4rem; }
	.state { margin-right: 0.5rem; overflow-wrap: anywhere; }
	form { display: flex; flex-direction: column; gap: 0.3rem; }
	input { padding: 0.25rem 0.4rem; border-radius: 0.3rem; border: 1px solid var(--color-border); background: var(--color-bg-secondary); color: var(--color-text); font-size: 0.75rem; }
	.buttons { display: flex; gap: 0.6rem; align-items: center; }
	.go { padding: 0.2rem 0.5rem; border-radius: 0.3rem; border: 1px solid var(--color-primary); background: var(--color-bg-secondary); color: var(--color-text); font-size: 0.75rem; cursor: pointer; }
	.invalid { margin: 0; color: var(--color-error); }
	.link { border: 0; background: none; padding: 0; font: inherit; color: var(--color-primary); cursor: pointer; }
</style>
