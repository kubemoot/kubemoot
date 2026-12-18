<script lang="ts">
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { KindDetailPage, MootArchetypeDescription } from '#lib/components/resources/index.js';
	import { mootsOnArchetype } from '#lib/archetype-view.js';
	import type { Moot, MootArchetype } from '#lib/types/kubemoot.js';

	let moots = $state<Moot[]>([]);
	let mootsProblem = $state<string | null>(null);

	const name = $derived(page.params.name as string);

	// Who uses the archetype is read apart from the archetype: a person who may not list Moots still reads it.
	async function loadMoots() {
		try {
			const res = await fetch(resolve('/api/kubemoot/moots'));
			const data = await res.json();
			if (!res.ok) throw new Error(typeof data?.error === 'string' ? data.error : 'The Moots could not be read.');
			moots = data.items ?? [];
			mootsProblem = null;
		} catch (e) {
			moots = [];
			mootsProblem = e instanceof Error ? e.message : 'The Moots could not be read.';
		}
	}

	const users = $derived(
		mootsOnArchetype(name, moots).map((moot) => ({ label: moot, href: resolve('/moot/[name]', { name: moot }) }))
	);
</script>

<KindDetailPage plural="mootarchetypes" route="/mootarchetypes/[name]" kind="Moot archetype" clusterScoped onReload={() => void loadMoots()}>
	{#snippet body(archetype)}
		<MootArchetypeDescription archetype={archetype as MootArchetype} moots={users} {mootsProblem} />
	{/snippet}
</KindDetailPage>
