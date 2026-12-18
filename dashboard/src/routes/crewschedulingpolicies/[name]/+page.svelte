<script lang="ts">
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { KindDetailPage, SchedulingPolicyDescription } from '#lib/components/resources/index.js';
	import { crewsUsingPolicy } from '#lib/scheduling-policy-view.js';
	import type { Crew } from '#lib/types/kubemoot.js';

	let crews = $state<Crew[]>([]);
	let crewsProblem = $state<string | null>(null);

	const name = $derived(page.params.name as string);
	const namespace = $derived(page.url.searchParams.get('namespace') ?? '');

	// Who uses the policy is read apart from the policy: a person who may not list crews still reads it.
	async function loadCrews() {
		try {
			const res = await fetch(`${resolve('/api/kubemoot/crews')}?namespace=${encodeURIComponent(namespace)}`);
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
		crewsUsingPolicy(name, namespace, crews).map((key) => {
			const [ns, crew] = key.split('/');
			return { label: key, href: `${resolve('/crews/[name]', { name: crew })}?namespace=${ns}` };
		})
	);
</script>

<KindDetailPage plural="crewschedulingpolicies" route="/crewschedulingpolicies/[name]" kind="Scheduling policy" onReload={() => void loadCrews()}>
	{#snippet body(policy)}
		<SchedulingPolicyDescription {policy} crews={users} {crewsProblem} />
	{/snippet}
</KindDetailPage>
