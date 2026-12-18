<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { crew, namespace } from '#lib/stores/index.js';
	import { entryLabel, pickerLabel, technicalNameHint, type CrewEntry } from '#lib/crew-display-name.js';
	import { menuWidth } from '#lib/menu-width.js';
	import { crewsOfMoot, mootOptionLabel, type MootEntry } from '#lib/moot-directory.js';
	import { NO_ALL, NO_SELECTION, resolveSelection, sameSelection, wantedSelection, withSelection, type Selection } from '#lib/moot-selection.js';

	interface Props {
		moots: MootEntry[];
		crews: CrewEntry[];
		loading?: boolean;
		/** Show the Crew selector too (a `crew` page); a `moot` page has the Moot selector only. */
		showCrew?: boolean;
		/** The page lists objects, so each selector may choose All (all Moots only for a person who may list across namespaces). */
		listsAll?: boolean;
		canListAll?: boolean;
	}

	let { moots, crews, loading = false, showCrew = true, listsAll = false, canListAll = false }: Props = $props();

	const allowed = $derived(listsAll ? { allMoots: canListAll, allCrews: showCrew } : NO_ALL);

	// The crews of the chosen Moot only: choosing a Moot narrows the list.
	const inside = $derived(crewsOfMoot(crews, $namespace));

	// Each menu is as wide as its longest option (plus room for the arrow), up to a sensible maximum,
	// so a name is never cut to "crew-o..." in a wide window.
	const mootWidth = $derived(menuWidth(moots.map(mootOptionLabel)));
	const crewWidth = $derived(menuWidth(inside.map((c) => pickerLabel(c, inside))));

	function chooseMoot(event: Event) {
		const next = resolveSelection({ namespace: (event.currentTarget as HTMLSelectElement).value, crew: '' }, crews, moots, allowed);
		namespace.set(next.namespace);
		crew.set(next.crew);
	}

	function chooseCrew(event: Event) {
		crew.set((event.currentTarget as HTMLSelectElement).value);
	}

	// The address decides the first choice, else the one this browser remembered. Afterwards the
	// choice is the person's own and the address follows it, so a link reproduces it. A choice that
	// no longer exists (a crew removed, a namespace the person lost the right to read) gives way
	// to the first that does; "All" is offered only on the pages that list objects.
	let started = false;
	$effect(() => {
		if (loading) return;
		const current: Selection = { namespace: $namespace, crew: $crew };
		const wanted = started ? current : wantedSelection(page.url.search, current);
		started = true;
		const resolved = resolveSelection(wanted, crews, moots, allowed);
		if (!sameSelection(resolved, current)) {
			namespace.set(resolved.namespace);
			crew.set(resolved.crew);
		}
		const inAddress = wantedSelection(page.url.search, NO_SELECTION);
		if (!sameSelection(inAddress, resolved)) {
			void goto(`${page.url.pathname}?${withSelection(page.url.search, resolved)}`, { replaceState: true });
		}
	});
</script>

<div class="selector">
	{#if loading}
		<span class="loading">Loading...</span>
	{:else if moots.length === 0}
		<span class="loading">No Moot you may read</span>
	{:else}
		<label for="moot-select">Moot:</label>
		<select id="moot-select" style:width={mootWidth} value={$namespace} onchange={chooseMoot}>
			{#if allowed.allMoots}<option value="">All</option>{/if}
			{#each moots as m (m.namespace)}
				<option value={m.namespace}>{mootOptionLabel(m)}</option>
			{/each}
		</select>
		{#if showCrew}
		<label for="crew-select">Crew:</label>
		<select id="crew-select" style:width={crewWidth} value={$crew} onchange={chooseCrew} disabled={inside.length === 0 && (!allowed.allCrews || $namespace === '')}>
			{#if allowed.allCrews}<option value="">All</option>{/if}
			{#each inside as c (c.crew)}
				{@const label = entryLabel(c)}
				<option value={c.crew} title={technicalNameHint(label, c.crew)}>{pickerLabel(c, inside)}</option>
			{/each}
		</select>
		{/if}
	{/if}
</div>

<style>
	.selector {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		min-width: 0;
	}

	label {
		font-size: 0.8rem;
		color: var(--color-text-muted);
		white-space: nowrap;
	}

	select {
		background-color: var(--color-bg-secondary);
		color: var(--color-text);
		border: 1px solid var(--color-border);
		border-radius: 0.375rem;
		padding: 0.375rem 2rem 0.375rem 0.75rem;
		font-size: 0.8rem;
		cursor: pointer;
		appearance: none;
		background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='12' height='12' viewBox='0 0 24 24' fill='none' stroke='%2394a3b8' stroke-width='2'%3E%3Cpolyline points='6 9 12 15 18 9'%3E%3C/polyline%3E%3C/svg%3E");
		background-repeat: no-repeat;
		background-position: right 0.5rem center;
		min-width: 120px;
		max-width: 24rem;
		text-overflow: ellipsis;
	}

	select:hover:not(:disabled),
	select:focus {
		border-color: var(--color-primary);
	}

	select:disabled {
		cursor: default;
		opacity: 0.6;
	}

	.loading {
		font-size: 0.8rem;
		color: var(--color-text-muted);
	}
</style>
