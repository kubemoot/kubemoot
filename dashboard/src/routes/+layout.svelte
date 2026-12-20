<script lang="ts">
	import { clearEveryoneView } from '#lib/everyone-view.js';
	import '../app.css';
	import { identityTitle, shortIdentity } from '#lib/identity-label.js';
	import { resolve } from '$app/paths';
	import { isDetailRoute, listsObjects, scopeOfRoute } from '#lib/page-definitions.js';
	import { LOADING_SCOPE, catalogFor } from '#lib/resource-namespace.js';
	import { page } from '$app/state';
	import { Sidebar, ConnectionBanner } from '#lib/components/layout/index.js';
	import { watchConnection } from '#lib/stores/connection.js';
	import { MootSelector, NamespaceMenu } from '#lib/components/common/index.js';
	import { onMount } from 'svelte';
	import { activeScope, canListAcrossNamespaces, catalogAccess, crewDirectory, dashboardMode, loadCrewDirectory, mootDirectory, refresh, resourceScope, themePref } from '#lib/stores/index.js';
	import { NO_CATALOG } from '#lib/moot-directory.js';
	import { fetchDashboardVersion } from '#lib/dashboard-version.js';

	// One rule decides the top-bar filter: the page's scope (page-definitions.ts). The Namespace menu is for
	// the list pages of shared infrastructure; the pages of one object are named in their address and never filter.
	const scope = $derived(scopeOfRoute(page.route.id));
	const showMenu = $derived(scope === 'namespace' && !isDetailRoute(page.route.id));
	const showMoot = $derived(scope === 'crew' || scope === 'moot');
	// The pages read the namespace they list from the store: the chosen Moot on a crew or moot page.
	$effect.pre(() => activeScope.set(scope));
	// The shared catalog (models, model servers, embedding models, MCP catalogs) lives in the operator's namespace.
	let catalog = $derived(catalogFor(page.route.id, $catalogAccess));

	interface Props {
		children: import('svelte').Snippet;
		data: { scoped: boolean; anonymousReadOnly: boolean; user: { username: string } | null };
	}

	let { children, data }: Props = $props();

	// The mode is fixed per deployment, so setting the store while the component
	// initialises gives the server render and the hydrated page the same controls.
	// svelte-ignore state_referenced_locally
	dashboardMode.set({ scoped: data.scoped });

	// The appearance choice was applied before the first paint by app.html; this keeps it in step
	// with the store and with the operating system when the choice is System.
	onMount(() => themePref.start());
	// One banner says when the dashboard server cannot be reached at all; any answer clears it.
	onMount(() => watchConnection(window));

	let namespacesLoading = $state(true);
	let version = $state('...');

	// Global auto-refresh driver. The refresh store carries enabled + interval,
	// and pages re-fetch when $refreshTrigger changes - but nothing ticked it.
	// This is that ticker: a single app-wide interval so views are live, not
	// static (the dashboard is a realtime system). Reading enabled/interval via
	// $derived means trigger()'s lastRefresh updates don't reset the interval.
	let refreshEnabled = $derived($refresh.enabled);
	let refreshInterval = $derived($refresh.interval);
	$effect(() => {
		if (!refreshEnabled) return;
		const ticker = setInterval(() => refresh.trigger(), refreshInterval);
		return () => clearInterval(ticker);
	});

	// The sign-in page stands alone: no data is fetched for it.
	const bare = $derived(page.route.id === '/signin');

	// What the layout shows beside every page (the crews, the version) is read with the signed-in
	// person's rights, so it is read again whenever the person changes: right after signing in
	// (the layout was loaded on the sign-in page, before any session existed) and after signing out.
	// A late answer for a person who has since changed is dropped.
	let loadedFor = 0;
	$effect(() => {
		const who = data.user?.username ?? null;
		const standalone = bare;
		const run = ++loadedFor;
		if (standalone) {
			namespacesLoading = false;
			if (who === null) {
				crewDirectory.set([]);
				mootDirectory.set([]);
				canListAcrossNamespaces.set(false);
				catalogAccess.set(NO_CATALOG);
				resourceScope.set(LOADING_SCOPE);
			}
			return;
		}
		namespacesLoading = true;
		resourceScope.set(LOADING_SCOPE);
		version = '...';
		void Promise.all([
			loadCrewDirectory(fetch, resolve('/api/namespaces'), () => run === loadedFor).then(() => {
				if (run === loadedFor) namespacesLoading = false;
			}),
			fetchDashboardVersion(fetch, resolve('/api/version')).then((found) => {
				if (run === loadedFor) version = found;
			})
		]);
	});
</script>

{#if bare}
	{@render children()}
{:else}
<div class="app">
	<Sidebar {version} />

	<div class="main">
		<ConnectionBanner />
		<header class="topbar">
			<div class="topbar-left">
				{#if showMenu}
					<NamespaceMenu readable={$mootDirectory.map((m) => m.namespace)} canListAll={$canListAcrossNamespaces} {catalog} loading={namespacesLoading} />
				{:else if showMoot}
					<MootSelector moots={$mootDirectory} crews={$crewDirectory} loading={namespacesLoading} showCrew={scope === 'crew'} listsAll={listsObjects(page.route.id) && !isDetailRoute(page.route.id)} canListAll={$canListAcrossNamespaces} />
				{/if}
			</div>
			<div class="topbar-right">
				{#if data.user}
					<span class="who" title={identityTitle(data.user.username)}>Signed in as <strong>{shortIdentity(data.user.username)}</strong></span>
					<form method="POST" action={resolve('/signout')} onsubmit={clearEveryoneView}>
						<button type="submit" class="signout">Sign out</button>
					</form>
				{:else if data.anonymousReadOnly}
					<span class="who">Read-only view</span>
					<a class="signin-link" href={resolve('/signin')}>Sign in</a>
				{/if}
			</div>
		</header>

		<main class="content">
			{#if showMenu && $resourceScope.state !== 'ready'}
				<p class="pending">{$resourceScope.state === 'none' ? 'No namespace you may read.' : 'Loading...'}</p>
			{:else}
				{@render children()}
			{/if}
		</main>
	</div>
</div>
{/if}

<style>
	.app {
		display: flex;
		height: 100vh;
		overflow: hidden;
	}

	.main {
		flex: 1;
		display: flex;
		flex-direction: column;
		overflow: hidden;
	}

	.topbar {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 1rem;
		padding: 0.75rem 1.5rem;
		background-color: var(--color-bg-secondary);
		border-bottom: 1px solid var(--color-border);
		flex-shrink: 0;
	}

	/* The name gives way before anything else moves: it truncates, Sign out stays in view. */
	.who {
		color: var(--color-text-muted);
		font-size: 0.875rem;
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.pending {
		color: var(--color-text-muted);
		font-size: 0.875rem;
	}

	.who strong {
		color: var(--color-text);
	}

	.topbar-left {
		flex: 0 1 auto;
		gap: 0.5rem;
	}

	.topbar-left :global(.selector) {
		min-width: 0;
	}

	.topbar-left :global(.selector select) {
		min-width: 0;
		width: 100%;
		text-overflow: ellipsis;
	}

	.topbar-right form {
		flex-shrink: 0;
	}

	.signout {
		flex-shrink: 0;
		white-space: nowrap;
		background: transparent;
		border: 1px solid var(--color-border);
		border-radius: 6px;
		color: var(--color-text);
		padding: 0.25rem 0.75rem;
		font-size: 0.8rem;
	}

	.signin-link {
		font-size: 0.875rem;
	}

	.topbar-left,
	.topbar-right {
		display: flex;
		align-items: center;
		min-width: 0;
		gap: 1rem;
	}

.content {
		flex: 1;
		overflow-y: auto;
		padding: 1.5rem;
	}
</style>
