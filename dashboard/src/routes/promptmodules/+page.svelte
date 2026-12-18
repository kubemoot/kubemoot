<script lang="ts">
	import ErrorReport from '#lib/components/common/ErrorReport.svelte';
	import { PageTitle } from '#lib/components/common/index.js';
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { catalogAccess, crew as crewChoice, refreshTrigger, resourceNamespace } from '#lib/stores/index.js';
	import { narrowToCrew } from '#lib/crew-narrowing.js';
	import { NO_VALUE } from '#lib/resource-status.js';
	import { plainPreview } from '#lib/chat-view.js';
	import { candidateOf, LAYERS, LAYER_LABELS, layerPhrase } from '#lib/prompt-layers.js';
	import { receivedFromRead, unreadableNote, type ReceivedLayers } from '#lib/prompt-received.js';
	import { oneOf, StickyChoice } from '#lib/sticky-choice.svelte.js';
	import { splitFrontmatter } from '#lib/prompt-frontmatter.js';
	import type { Agent, Crew, PromptModule } from '#lib/types/kubemoot.js';
	import { LiveList } from '#lib/client/liveList.svelte.js';

	const live = new LiveList<PromptModule>('promptmodules');
	// A crew's modules are the ones its spec and its agents list; the crews and agents say which.
	const crews = new LiveList<Crew>('crews');
	const agents = new LiveList<Agent>('agents');
	// The shared modules (base and archetypes) live in the operator's namespace, outside a chosen Moot. Under a
	// chosen Moot the list adds those the agents in view receive, read from each agent's layer map.
	const shared = new LiveList<PromptModule>('promptmodules');
	const operatorNamespace = $derived($catalogAccess.namespace);
	const wantShared = $derived($resourceNamespace !== '' && operatorNamespace !== '' && operatorNamespace !== $resourceNamespace);
	let read = $state<ReceivedLayers | null>(null);
	const received = $derived(wantShared ? receivedFromRead(shared.items, read) : []);
	const readNote = $derived(wantShared ? unreadableNote(read) : null);
	const narrowed = $derived([
		...narrowToCrew('promptmodules', live.items, $crewChoice, { crews: crews.items, agents: agents.items }),
		...received.map((item) => ({ item, shared: true }))
	]);
	const sharedKeys = $derived(new Set(narrowed.filter((n) => n.shared).map((n) => `${n.item.metadata.namespace}/${n.item.metadata.name}`)));

	/** What the agents in view receive, read by the server in one call; null when the call failed. */
	async function readReceived(moot: string, crewName: string): Promise<ReceivedLayers | null> {
		try {
			const res = await fetch(`${resolve('/api/kubemoot/prompt-received')}?namespace=${encodeURIComponent(moot)}&crew=${encodeURIComponent(crewName)}`);
			return res.ok ? ((await res.json()) as ReceivedLayers) : null;
		} catch {
			return null;
		}
	}

	$effect(() => {
		const on = wantShared;
		const operator = operatorNamespace;
		shared.stop();
		if (on) shared.start(operator);
		return () => shared.stop();
	});
	// Read again on each refresh, so a changed policy ConfigMap shows. A reply that arrives after the choice
	// has moved on is dropped, so an older answer never lands last.
	let readSeq = 0;
	$effect(() => {
		$refreshTrigger;
		const moot = $resourceNamespace;
		const crewName = $crewChoice;
		if (!wantShared) {
			read = null;
			return;
		}
		const mine = ++readSeq;
		void readReceived(moot, crewName).then((answer) => {
			if (mine === readSeq) read = answer;
		});
	});

	// The layer shown stays as the viewer left it; the default is every layer.
	const ALL = 'all';
	const layerFilter = new StickyChoice<string>('prompt-layer', ALL, oneOf([ALL, ...LAYERS]));
	onMount(() => {
		layerFilter.restore();
		live.start($resourceNamespace);
		crews.start($resourceNamespace);
		agents.start($resourceNamespace);
		return () => {
			live.stop();
			crews.stop();
			agents.stop();
		};
	});
	$effect(() => {
		live.setNamespace($resourceNamespace);
		crews.setNamespace($resourceNamespace);
		agents.setNamespace($resourceNamespace);
	});

	// Local aliases so the template narrows null in {#if err && err.length} etc.
	const err = $derived(live.error);
	const busy = $derived(live.loading);

	// Most general layer first, then the order the operator merges by, then the name.
	const sortedModules = $derived(
		narrowed
			.map((n) => n.item)
			.filter((m) => layerFilter.value === ALL || candidateOf(m).layer === layerFilter.value)
			.sort((a, b) => {
				const al = LAYERS.indexOf(candidateOf(a).layer);
				const bl = LAYERS.indexOf(candidateOf(b).layer);
				if (al !== bl) return al - bl;
				const ao = a.spec?.order ?? 999;
				const bo = b.spec?.order ?? 999;
				if (ao !== bo) return ao - bo;
				return a.metadata.name.localeCompare(b.metadata.name);
			})
	);

	// The words for a list with nothing in it: which layer and which namespaces were looked at.
	const emptyText = $derived.by(() => {
		const layer = layerFilter.value === ALL ? '' : ` in the ${LAYER_LABELS[layerFilter.value as keyof typeof LAYER_LABELS].toLowerCase()} layer`;
		const where = $resourceNamespace === '' ? ' in any namespace' : ` in namespace ${$resourceNamespace}`;
		return `No prompt modules found${layer}${where}.`;
	});

	function contentLength(m: PromptModule): number {
		return m.spec?.content?.length ?? 0;
	}

	/** The one line an ADL text offers about itself: its DESCRIPTION, else its DEFINE DOMAIN, else its first line. */
	function adlLine(body: string): string {
		const lines = body.split('\n').filter((l) => l.trim().length > 0);
		const desc = lines.find((l) => l.trim().startsWith('DESCRIPTION '));
		if (desc) return desc.trim().slice('DESCRIPTION '.length);
		const domain = lines.find((l) => l.trim().startsWith('DEFINE DOMAIN '));
		return domain ? domain.trim() : (lines[0]?.slice(0, 120) ?? '');
	}

	function firstLine(m: PromptModule): string {
		const { meta, body } = splitFrontmatter(m.spec?.content ?? '');
		// A file's own frontmatter describes it; a JSON schema has none; a legacy module's ADL text speaks for it.
		if (meta.description) return meta.description;
		if (m.spec?.file?.endsWith('.json')) return 'A JSON schema the runtime checks an answer against';
		return adlLine(body);
	}
</script>

<div class="page-header">
	<PageTitle route="/promptmodules" />
	<span class="count">{sortedModules.length}</span>
	<label class="filter">
		Layer
		<select value={layerFilter.value} onchange={(e) => layerFilter.set(e.currentTarget.value)}>
			<option value={ALL}>All layers</option>
			{#each LAYERS as layer (layer)}
				<option value={layer}>{LAYER_LABELS[layer]}</option>
			{/each}
		</select>
	</label>
</div>

{#if readNote}
	<p class="read-note">{readNote}</p>
{/if}

{#if err && sortedModules.length > 0}
	<p class="error-banner" title={err}>Could not refresh just now - showing last known data. ({err.length > 120 ? err.slice(0, 117) + '…' : err})</p>
{/if}

{#if busy && sortedModules.length === 0}
	<p class="status-msg">Loading prompt modules...</p>
{:else if err && sortedModules.length === 0}
	<p class="status-msg error"><ErrorReport message={err} /></p>
{:else if sortedModules.length === 0}
	<p class="status-msg">{emptyText}</p>
{:else}
	<table class="modules-table">
		<thead>
			<tr>
				<th class="col-order">Order</th>
				<th>Name</th>
				<th>File</th>
				<th class="col-use">Use</th>
				<th>Layer</th>
				<th>Description</th>
				<th class="col-namespace">Namespace</th>
				<th class="col-size">Size</th>
			</tr>
		</thead>
		<tbody>
			{#each sortedModules as m (m.metadata.namespace + '/' + m.metadata.name)}
				<tr>
					<td class="col-order mono">{m.spec?.order ?? NO_VALUE}</td>
					<td>
						<a
							class="mono name-link"
							href="{resolve('/promptmodules/[name]', { name: m.metadata.name })}?namespace={m.metadata.namespace}"
							>{m.metadata.name}</a>
						{#if sharedKeys.has(`${m.metadata.namespace}/${m.metadata.name}`)}<span class="muted"> shared</span>{/if}
					</td>
					<td class="mono muted">{m.spec?.file ?? '(no file)'}</td>
					<td class="col-use mono muted">{candidateOf(m).use}</td>
					<td class="muted">{layerPhrase(candidateOf(m).layer, candidateOf(m).archetype, candidateOf(m).role)}</td>
					<td><div class="desc">{plainPreview(firstLine(m))}</div></td>
					<td class="col-namespace mono muted">{m.metadata.namespace}</td>
					<td class="col-size mono muted">{contentLength(m).toLocaleString()} chars</td>
				</tr>
			{/each}
		</tbody>
	</table>
{/if}

<style>
	.page-header {
		display: flex;
		align-items: center;
		gap: 0.75rem;
		margin-bottom: 0.5rem;
	}
	.count {
		background: var(--color-bg-tertiary);
		padding: 0.15rem 0.6rem;
		border-radius: 999px;
		font-size: 0.8rem;
		color: var(--color-text-muted);
	}

	.read-note { margin: 0 0 0.5rem; font-size: 0.8rem; color: var(--color-text-muted); }
	.status-msg { color: var(--color-text-muted); padding: 2rem; text-align: center; }
	.status-msg.error { color: var(--color-error); }

	.error-banner {
		font-size: 0.8rem;
		color: var(--color-warning, #f59e0b);
		background: rgba(245, 158, 11, 0.08);
		border: 1px solid rgba(245, 158, 11, 0.25);
		padding: 0.5rem 0.75rem;
		border-radius: 0.375rem;
		margin-bottom: 1rem;
	}

	.modules-table {
		width: 100%;
		border-collapse: collapse;
		font-size: 0.85rem;
		background: var(--color-bg-secondary);
		border: 1px solid var(--color-border);
		border-radius: 0.5rem;
		overflow: hidden;
	}

	.modules-table th {
		text-align: left;
		padding: 0.6rem 0.9rem;
		color: var(--color-text-muted);
		font-weight: 500;
		font-size: 0.75rem;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		background: var(--color-bg-tertiary);
		border-bottom: 1px solid var(--color-border);
	}

	.modules-table td {
		padding: 0.55rem 0.9rem;
		border-bottom: 1px solid var(--color-border);
		vertical-align: top;
	}

	.modules-table tr:last-child td { border-bottom: none; }

	.mono { font-family: var(--font-mono); font-size: 0.8rem; }
	.muted { color: var(--color-text-muted); }

	.name-link {
		color: var(--color-primary);
		text-decoration: none;
	}
	.name-link:hover { text-decoration: underline; }

	.col-order { width: 5rem; }
	.col-namespace { width: 12rem; }
	.col-size { width: 7rem; white-space: nowrap; }

	.col-use { width: 4.5rem; }
	.filter { display: inline-flex; align-items: center; gap: 0.4rem; margin-left: auto; font-size: 0.8rem; color: var(--color-text-muted); }
	.filter select { font: inherit; padding: 0.25rem 0.5rem; border: 1px solid var(--color-border); border-radius: 0.375rem; background: var(--color-bg-secondary); color: var(--color-text); }

	.desc {
		display: -webkit-box;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		-webkit-box-orient: vertical;
		overflow: hidden;
		font-size: 0.8rem;
		color: var(--color-text);
		line-height: 1.4;
	}
</style>
