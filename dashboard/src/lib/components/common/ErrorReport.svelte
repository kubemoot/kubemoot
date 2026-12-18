<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { copyText } from '#lib/clipboard.js';
	import { classify } from '#lib/error-reason.js';
	import { buildErrorReport, issueUrl } from '#lib/error-report.js';
	import { loadComponentVersions, type ComponentVersions } from '#lib/system-info.js';
	import { connectionLost } from '#lib/stores/connection.js';

	interface Props {
		/** The message the page shows. */
		message: string;
		/** The HTTP status, when the server answered. */
		status?: number;
		/** The request never got an answer. */
		network?: boolean;
		timedOut?: boolean;
		/** What was attempted: the method and the route path (the query is dropped from the report). */
		method?: string;
		path?: string;
		/** Show the report buttons even while the connection banner already reports a lost connection. */
		always?: boolean;
	}

	let { message, status, network, timedOut, method, path, always = false }: Props = $props();

	let versions = $state<ComponentVersions | null>(null);
	let copied = $state(false);
	let fallback = $state<string | null>(null);
	let fallbackBox = $state<HTMLTextAreaElement | null>(null);

	// Read ahead, so the click handler has everything it needs and writes the clipboard at once.
	onMount(() => {
		void loadComponentVersions().then((found) => {
			versions = found;
		});
	});

	const failure = $derived(classify({ message, status, network, timedOut }));
	const report = $derived(
		buildErrorReport({
			failure,
			request: path ? { method, path } : undefined,
			page: page.url.pathname,
			now: new Date(),
			userAgent: typeof navigator === 'undefined' ? 'unknown' : navigator.userAgent,
			versions
		})
	);
	// One banner reports a lost connection for the whole app; the panels then show only their message.
	const bannerCovers = $derived(!always && $connectionLost !== null && failure.network === true);

	async function copy() {
		const text = report;
		try {
			await copyText(text);
			fallback = null;
			copied = true;
		} catch {
			fallback = text;
			queueMicrotask(() => fallbackBox?.select());
		}
	}
</script>

<span class="error-report">
	<span class="message">{message}</span>
	{#if !bannerCovers}
		<span class="report-actions">
			<button type="button" class="report-btn" onclick={copy}>{copied ? 'Report copied' : 'Copy report'}</button>
			<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- an outside address -->
			<a class="report-btn" href={issueUrl(message, report)} target="_blank" rel="noopener noreferrer">Open an issue</a>
		</span>
		{#if fallback !== null}
			<textarea class="report-text" readonly rows="8" bind:this={fallbackBox} value={fallback} aria-label="Error report to copy"></textarea>
		{/if}
	{/if}
</span>

<style>
	.error-report {
		display: inline-flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem;
	}

	.report-actions {
		display: inline-flex;
		gap: 0.375rem;
	}

	.report-btn {
		font-size: 0.7rem;
		padding: 0.1rem 0.45rem;
		border: 1px solid var(--color-border);
		border-radius: 4px;
		background: transparent;
		color: var(--color-text-muted);
		cursor: pointer;
		text-decoration: none;
	}

	.report-btn:hover {
		color: var(--color-text);
	}

	.report-text {
		width: 100%;
		font-family: monospace;
		font-size: 0.7rem;
	}
</style>
