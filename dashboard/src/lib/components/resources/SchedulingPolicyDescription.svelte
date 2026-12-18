<script lang="ts">
	import type { DeclaredObject } from '#lib/types/kubemoot.js';
	import { KIND_VIEWS } from '#lib/kind-views.js';
	import Section from '../common/Section.svelte';
	import KindDescription from './KindDescription.svelte';
	import UsedBy from './UsedBy.svelte';

	interface Props {
		policy: DeclaredObject;
		/** The crews that name it, as links. */
		crews: readonly { label: string; href: string }[];
		crewsProblem?: string | null;
	}

	let { policy, crews, crewsProblem = null }: Props = $props();
</script>

<div class="sections">
	<KindDescription resource={policy} view={KIND_VIEWS.crewschedulingpolicies} />
	<Section title="Crews that use this policy ({crews.length})">
		<UsedBy items={crews} what="crews" empty="No crew names this policy in spec.schedulingPolicyRef that you may see." problem={crewsProblem} />
	</Section>
</div>

<style>
	.sections { display: flex; flex-direction: column; gap: 1.5rem; }
</style>
