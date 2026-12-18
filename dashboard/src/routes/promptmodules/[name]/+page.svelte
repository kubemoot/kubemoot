<script lang="ts">
	import ErrorReport from '#lib/components/common/ErrorReport.svelte';
	import { ResourceView, PageTitle, InfoPopover } from '#lib/components/common/index.js';
	import { errorOnFailure, loadingOnStart } from '#lib/client/refresh-state.js';
	import { NO_VALUE, yesNo } from '#lib/resource-status.js';
	import { PromptText } from '#lib/components/resources/index.js';
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { namespace, refreshTrigger } from '#lib/stores/index.js';
	import { candidateOf, layerPhrase, USE_MEANINGS, LAYER_LABELS, type LayerSource, type ParsedLayers } from '#lib/prompt-layers.js';
	import { splitFrontmatter } from '#lib/prompt-frontmatter.js';
	import { moduleUsers, type ModuleUser } from '#lib/prompt-users.js';
	import type { PromptModule, Agent } from '#lib/types/kubemoot.js';

	// Agents whose layers.json is read to see which modules they use; a cluster has few, and each read is one small ConfigMap.
	const MOST_AGENTS_READ = 60;
	const READ_AT_ONCE = 6;

	let module = $state<PromptModule | null>(null);
	let users = $state<ModuleUser[]>([]);
	let usersProblem = $state<string | null>(null);
	let showSource = $state(false);
	let loaded = false;
	let loading = $state(true);
	let error = $state<string | null>(null);

	const name = $derived(page.params.name as string);
	const ns = $derived(page.url.searchParams.get('namespace') || $namespace || 'kubemoot');
	const info = $derived(module ? candidateOf(module) : null);
	const parts = $derived(module?.spec?.content === undefined ? null : splitFrontmatter(module.spec.content));

	async function fetchModule() {
		loading = loadingOnStart(loaded);
		error = null;
		try {
			const res = await fetch(`${resolve('/api/kubemoot/promptmodules/[name]', { name })}?namespace=${ns}`);
			const data = await res.json();
			if (data.error) throw new Error(data.error);
			module = data;
			void fetchUsers(data);
		} catch (e) {
			error = errorOnFailure(loaded, e, 'Failed to fetch prompt module');
		} finally {
			loaded = loaded || error === null;
			loading = false;
		}
	}

	/** The agents of a namespace, or of every namespace when the module is one every agent reads and the person may list them. */
	async function listAgents(moduleNs: string, wide: boolean): Promise<Agent[]> {
		const read = async (agentNs: string): Promise<Agent[]> => {
			const res = await fetch(`${resolve('/api/kubemoot/agents')}?namespace=${encodeURIComponent(agentNs)}`);
			if (!res.ok) throw new Error('The agents could not be listed.');
			return (await res.json()).items ?? [];
		};
		if (wide) {
			try {
				return await read('');
			} catch {
				// A person who may not list across namespaces still sees the module's own.
			}
		}
		return read(moduleNs);
	}

	async function layersOf(agent: Agent): Promise<[string, LayerSource[]]> {
		const agentNs = agent.metadata.namespace ?? '';
		const key = `${agentNs}/${agent.metadata.name}`;
		try {
			const res = await fetch(`${resolve('/api/kubemoot/agents/[name]/prompt', { name: agent.metadata.name })}?namespace=${encodeURIComponent(agentNs)}&fields=layers`);
			const layers: ParsedLayers | null = res.ok ? ((await res.json()).layers ?? null) : null;
			return [key, layers?.sources ?? []];
		} catch {
			return [key, []];
		}
	}

	async function readLayers(agents: Agent[]): Promise<Map<string, LayerSource[]>> {
		const queue = agents.slice(0, MOST_AGENTS_READ);
		const found = new Map<string, LayerSource[]>();
		const worker = async () => {
			for (let agent = queue.shift(); agent; agent = queue.shift()) {
				const [key, sources] = await layersOf(agent);
				found.set(key, sources);
			}
		};
		await Promise.all(Array.from({ length: Math.min(READ_AT_ONCE, queue.length) }, worker));
		return found;
	}

	async function fetchUsers(m: PromptModule) {
		const c = candidateOf(m);
		const moduleNs = m.metadata.namespace ?? ns;
		// The base and archetype layers live in the operator's namespace and reach agents everywhere.
		const wide = c.layer === 'base' || c.layer === 'moot-archetype' || c.layer === 'crew-archetype';
		try {
			const agents = await listAgents(moduleNs, wide);
			users = moduleUsers(m.metadata.name, c.layer, agents, await readLayers(agents));
			usersProblem = agents.length > MOST_AGENTS_READ ? `Only the first ${MOST_AGENTS_READ} of ${agents.length} agents were checked for use through layers.` : null;
		} catch (e) {
			users = [];
			usersProblem = e instanceof Error ? e.message : 'The agents could not be listed.';
		}
	}

	$effect(() => {
		ns;
		$refreshTrigger;
		fetchModule();
	});

	// The rows of the file table; a row with no value is left out, so the table holds only what the module says.
	const fileRows = $derived.by(() => {
		if (!module || !info) return [];
		const rows: { label: string; value: string; mono?: boolean }[] = [
			{ label: 'File', value: module.spec?.file ?? 'None: a legacy module, a system file named for the module', mono: true },
			{ label: 'Use', value: info.use },
			{ label: 'Layer', value: LAYER_LABELS[info.layer] },
			{ label: 'Archetype', value: info.archetype ?? '', mono: true },
			{ label: 'Role', value: info.role ?? '', mono: true },
			{ label: 'Agent', value: info.agent ?? '', mono: true },
			{ label: 'Ready', value: yesNo(module.status?.ready) }
		];
		return rows.filter((r) => r.value !== '');
	});

	/** How an agent gets the module: the list it names it in, or the layer that carries it, with the archetype and role. */
	const viaText = (u: ModuleUser) => u.via.map((v) => (v === 'promptRefs' ? 'spec.promptRefs' : layerText)).join(' and ');
	const layerText = $derived(info ? layerPhrase(info.layer, info.archetype, info.role) : 'its layer');
</script>

<div class="detail-header">
	<a href="{resolve('/promptmodules')}" class="back-link">&larr; Prompt Modules</a>
	{#if module}
		<PageTitle mono route="/promptmodules/[name]" title={module.metadata.name} />
		<span class="order-badge">order {module.spec?.order ?? NO_VALUE}</span>
	{/if}
</div>

{#if loading}
	<p class="status-msg">Loading...</p>
{:else if error}
	<p class="status-msg error"><ErrorReport message={error} /></p>
{:else if module && info}
	<ResourceView resource={module}>
		<div class="meta-row">
			<span><strong>Namespace:</strong> <code>{module.metadata.namespace}</code></span>
			<span><strong>Size:</strong> {(module.spec?.content?.length ?? 0).toLocaleString()} chars</span>
			<span><strong>Created:</strong> {module.metadata.creationTimestamp ? new Date(module.metadata.creationTimestamp).toLocaleString() : NO_VALUE}</span>
		</div>

		<h2>
			File
			<InfoPopover
				label="About a prompt file"
				lines={[
					'A module provides one file. Its layer says whose words they are and where they sit in the merge: a later layer replaces a file of the same name in an earlier one.',
					...Object.entries(USE_MEANINGS).map(([use, meaning]) => `${use}: ${meaning}`)
				]}
			/>
		</h2>
		<table class="refs-table"><tbody>
			{#each fileRows as row (row.label)}
				<tr><th>{row.label}</th><td class:mono={row.mono}>{row.value}</td></tr>
			{/each}
		</tbody></table>

		<h2>Content</h2>
		<div class="switch" role="group" aria-label="Content view">
			<button type="button" class="seg" class:on={!showSource} aria-pressed={!showSource} onclick={() => (showSource = false)}>Rendered</button>
			<button type="button" class="seg" class:on={showSource} aria-pressed={showSource} onclick={() => (showSource = true)}>Source</button>
		</div>
		{#if parts === null}
			<p class="muted">This module has no content.</p>
		{:else if showSource}
			<pre class="adl-content">{module.spec.content}</pre>
		{:else}
			<div class="rendered"><PromptText text={parts.body} json={module.spec?.file?.endsWith('.json') ?? false} /></div>
		{/if}

		<h2>Referenced By {users.length > 0 ? `(${users.length})` : ''}</h2>
		{#if usersProblem}<p class="muted">{usersProblem}</p>{/if}
		{#if users.length === 0}
			<p class="muted">No agent that you may see lists this module in <code>spec.promptRefs</code> or has it in its layers.</p>
		{:else}
			<table class="refs-table">
				<thead>
					<tr><th>Agent</th><th>Namespace</th><th>Through</th></tr>
				</thead>
				<tbody>
					{#each users as u (u.key)}
						<tr>
							<td><a class="mono link" href="{resolve('/agents/[name]', { name: u.name })}?namespace={u.namespace}">{u.name}</a></td>
							<td class="mono">{u.namespace}</td>
							<td>{viaText(u)}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}
	</ResourceView>
{/if}

<style>
	.detail-header {
		display: flex;
		align-items: center;
		gap: 1rem;
		margin-bottom: 1.25rem;
		flex-wrap: wrap;
	}
	.back-link {
		color: var(--color-text-muted);
		font-size: 0.85rem;
		text-decoration: none;
	}
	.back-link:hover { text-decoration: underline; }
	.order-badge {
		font-size: 0.75rem;
		font-family: var(--font-mono);
		padding: 0.15rem 0.6rem;
		border-radius: 999px;
		background: var(--color-bg-tertiary);
		color: var(--color-text-muted);
		border: 1px solid var(--color-border);
	}

	.meta-row {
		display: flex;
		gap: 1.5rem;
		flex-wrap: wrap;
		font-size: 0.85rem;
		color: var(--color-text-muted);
		margin-bottom: 1.5rem;
	}
	.meta-row code {
		font-family: var(--font-mono);
		font-size: 0.78rem;
		color: var(--color-cyan);
	}

	h2 {
		font-size: 0.9rem;
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		color: var(--color-text-muted);
		margin-top: 1.5rem;
		margin-bottom: 0.75rem;
	}

	.adl-content {
		font-family: var(--font-mono);
		font-size: 0.8rem;
		line-height: 1.5;
		background: var(--color-bg-secondary);
		border: 1px solid var(--color-border);
		border-radius: 0.5rem;
		padding: 1rem 1.25rem;
		white-space: pre-wrap;
		word-break: break-word;
		max-height: 60vh;
		overflow-y: auto;
		color: var(--color-text);
	}

	.status-msg { color: var(--color-text-muted); padding: 2rem; text-align: center; }
	.status-msg.error { color: var(--color-error); }
	.muted { color: var(--color-text-muted); font-size: 0.85rem; }

	.refs-table {
		width: 100%;
		border-collapse: collapse;
		font-size: 0.85rem;
		background: var(--color-bg-secondary);
		border: 1px solid var(--color-border);
		border-radius: 0.5rem;
		overflow: hidden;
	}
	.refs-table th {
		text-align: left;
		padding: 0.55rem 0.9rem;
		color: var(--color-text-muted);
		font-weight: 500;
		font-size: 0.75rem;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		background: var(--color-bg-tertiary);
		border-bottom: 1px solid var(--color-border);
	}
	.refs-table td {
		padding: 0.55rem 0.9rem;
		border-bottom: 1px solid var(--color-border);
	}
	.refs-table tr:last-child td { border-bottom: none; }
	.mono { font-family: var(--font-mono); font-size: 0.8rem; }
	.link { color: var(--color-primary); text-decoration: none; }
	.link:hover { text-decoration: underline; }
	.switch { display: flex; gap: 0.4rem; margin-bottom: 0.6rem; }
	.seg {
		font: inherit;
		font-size: 0.8rem;
		padding: 0.3rem 0.75rem;
		border: 1px solid var(--color-border);
		border-radius: 0.375rem;
		background: var(--color-bg-secondary);
		color: var(--color-text);
		cursor: pointer;
	}
	.seg.on { background: var(--color-bg-tertiary); border-color: var(--color-primary); }
	.rendered {
		background: var(--color-bg-secondary);
		border: 1px solid var(--color-border);
		border-radius: 0.5rem;
		padding: 0.5rem 1.25rem;
		max-height: 60vh;
		overflow-y: auto;
	}
</style>
