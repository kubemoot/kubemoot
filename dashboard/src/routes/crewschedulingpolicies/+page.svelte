<script lang="ts">
	import { onMount } from 'svelte';
	import { KindListPage } from '#lib/components/resources/index.js';
	import { resourceNamespace } from '#lib/stores/index.js';
	import { LiveList } from '#lib/client/liveList.svelte.js';
	import type { Crew } from '#lib/types/kubemoot.js';

	// A policy names no crew; the crews that name it say whose it is, for the crew choice.
	const crews = new LiveList<Crew>('crews');
	onMount(() => {
		crews.start($resourceNamespace);
		return () => crews.stop();
	});
	$effect(() => crews.setNamespace($resourceNamespace));
</script>

<KindListPage
	plural="crewschedulingpolicies"
	route="/crewschedulingpolicies"
	noun="scheduling policies"
	appears="A policy appears when a CrewSchedulingPolicy is declared; a crew uses it by naming it in spec.schedulingPolicyRef."
	ownerCrews={crews.items}
/>
