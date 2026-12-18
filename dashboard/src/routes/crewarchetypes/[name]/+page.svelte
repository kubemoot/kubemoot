<script lang="ts">
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { KindDetailPage, CrewArchetypeDescription } from '#lib/components/resources/index.js';
	import { crewsOnArchetype } from '#lib/archetype-view.js';
	import type { Crew, CrewArchetype } from '#lib/types/kubemoot.js';

	let crews = $state<Crew[]>([]);
	let crewsProblem = $state<string | null>(null);

	const name = $derived(page.params.name as string);

	// Who uses the archetype is read apart from the archetype: a person who may not list crews still reads it.
	async function loadCrews() {
		try {
			const res = await fetch(`${resolve('/api/kubemoot/crews')}?namespace=`);
			const data = await res.json();
			if (!res.ok) throw new Error(typeof data?.error === 'string' ? data.error : 'The crews could not be read.');
			crews = data.items ?? [];
			crewsProblem = null;
		} catch (e) {
			crews = [];
			crewsProblem = e instanceof Error ? e.message : 'The crews could not be read.';
		}
	}

	const users = $derived(
		crewsOnArchetype(name, crews).map((key) => {
			const [namespace, crew] = key.split('/');
			return { label: key, href: `${resolve('/crews/[name]', { name: crew })}?namespace=${namespace}` };
		})
	);
</script>

<KindDetailPage plural="crewarchetypes" route="/crewarchetypes/[name]" kind="Crew archetype" clusterScoped onReload={() => void loadCrews()}>
	{#snippet body(archetype)}
		<CrewArchetypeDescription archetype={archetype as CrewArchetype} crews={users} {crewsProblem} />
	{/snippet}
</KindDetailPage>
