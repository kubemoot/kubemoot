<script lang="ts">
	import { filesByRole, settingsOf, signalFlags } from '#lib/archetype-view.js';
	import type { CrewArchetype } from '#lib/types/kubemoot.js';
	import ConditionList from '../common/ConditionList.svelte';
	import DataTable from '../common/DataTable.svelte';
	import InfoRow from '../common/InfoRow.svelte';
	import Section from '../common/Section.svelte';
	import UsedBy from './UsedBy.svelte';

	interface Props {
		archetype: CrewArchetype;
		/** The crews that run on it, as links. */
		crews: readonly { label: string; href: string }[];
		crewsProblem?: string | null;
	}

	let { archetype, crews, crewsProblem = null }: Props = $props();

	const spec = $derived(archetype.spec ?? {});
	const files = $derived(filesByRole(archetype.status));
	const review = $derived(settingsOf(spec.review));
	const ratify = $derived(settingsOf(spec.ratify));
	const recheck = $derived(settingsOf(spec.recheck));
</script>

<div class="sections">
	<Section title="Description">
		<p class="text">{spec.description || 'This archetype has no description.'}</p>
	</Section>

	<Section title="Status">
		<InfoRow label="Valid" value={archetype.status?.valid ? 'Yes' : 'No'} />
		<InfoRow label="Message" value={archetype.status?.message} />
	</Section>

	<Section title="Roles ({spec.roles?.length ?? 0})">
		<DataTable
			columns={[{ key: 'name', label: 'Role', mono: true }, { key: 'description', label: 'What the role does' }]}
			rows={(spec.roles ?? []).map((r) => ({ name: r.name, description: r.description ?? '' }))}
			empty="The archetype declares no roles, so every agent takes the files that name no role."
		/>
	</Section>

	<Section title="Phases ({spec.phases?.length ?? 0})">
		<DataTable
			columns={[{ key: 'name', label: 'Phase', mono: true }, { key: 'role', label: 'Purpose' }, { key: 'description', label: 'What happens' }]}
			rows={(spec.phases ?? []).map((p) => ({ name: p.name, role: p.role ?? '', description: p.description ?? '' }))}
		/>
	</Section>

	<Section title="Signals ({spec.signals?.length ?? 0})">
		<DataTable
			columns={[{ key: 'name', label: 'Signal', mono: true }, { key: 'meaning', label: 'Meaning' }, { key: 'flags', label: 'Kind' }]}
			rows={(spec.signals ?? []).map((s) => ({ name: s.name, meaning: s.meaning ?? '', flags: signalFlags(s).join(', ') }))}
			empty="The archetype declares no signals, so agents have no signal tool."
		/>
	</Section>

	<Section title="State machine">
		{#if spec.stateMachine}
			<InfoRow label="Starts in" value={spec.stateMachine.initial} mono />
			<DataTable
				columns={[{ key: 'from', label: 'From', mono: true }, { key: 'to', label: 'To', mono: true }, { key: 'on', label: 'When' }]}
				rows={spec.stateMachine.transitions.map((t) => ({ from: t.from, to: t.to, on: t.on ?? '' }))}
			/>
		{:else}
			<p class="text">No state machine is declared: the phases follow one another in the order they are listed.</p>
		{/if}
	</Section>

	<Section title="Recheck, review and ratify">
		<h3>Recheck</h3>
		{#each recheck as s (s.label)}<InfoRow label={s.label} value={s.value} />{:else}<p class="text">Not set: a thread may have one question.</p>{/each}
		<h3>Review</h3>
		{#each review as s (s.label)}<InfoRow label={s.label} value={s.value} />{:else}<p class="text">Not set: every analyst reviews.</p>{/each}
		<h3>Ratify</h3>
		{#each ratify as s (s.label)}<InfoRow label={s.label} value={s.value} />{:else}<p class="text">Not set: the draft is released without ratification.</p>{/each}
	</Section>

	<Section title="Default scheduling">
		{#if spec.scheduling}
			<InfoRow label="Phases with rules" value={(spec.scheduling.rules ?? []).map((r) => r.phase).join(', ')} mono />
			<InfoRow label="Quality bias" value={Object.entries(spec.scheduling.qualityBias ?? {}).map(([k, v]) => `${k} ${v}`).join(', ')} />
			<InfoRow label="Placement policy" value={spec.scheduling.placementPolicy} />
			<p class="text">Crews on this archetype that name no scheduling policy use these rules.</p>
		{:else}
			<p class="text">The archetype carries no scheduling policy: a crew that names none uses the install default.</p>
		{/if}
	</Section>

	<Section title="Behavior files">
		{#each files as group (group.role ?? '')}
			<h3>{group.role ? `Role ${group.role}` : 'Every role'}</h3>
			<ul class="files">
				{#each group.files as f (f)}<li class="mono">{f}</li>{/each}
			</ul>
		{:else}
			<p class="text">No behavior files are resolved for this archetype.</p>
		{/each}
	</Section>

	<Section title="Conditions">
		<ConditionList conditions={archetype.status?.conditions} />
	</Section>

	<Section title="Crews on this archetype ({crews.length})">
		<UsedBy items={crews} what="crews" problem={crewsProblem} />
	</Section>
</div>

<style>
	.sections { display: flex; flex-direction: column; gap: 1.5rem; }
	.text { margin: 0; font-size: 0.85rem; color: var(--color-text); }
	h3 { margin: 0.8rem 0 0.3rem; font-size: 0.8rem; text-transform: uppercase; letter-spacing: 0.04em; color: var(--color-text-muted); }
	h3:first-child { margin-top: 0; }
	.files { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 0.2rem; }
	.mono { font-family: var(--font-mono); font-size: 0.8rem; }
</style>
