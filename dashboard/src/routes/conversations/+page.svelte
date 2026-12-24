<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { tooltip } from '#lib/tooltip.js';
	import { ACTIONS } from '#lib/action-definitions.js';
	import {
		crewDirectory,
		sortedThreads,
		initDiscussions,
		forgetThreads,
		showChatDetails,
		selectedScope as chosenScope,
		mootDirectory,
		refreshTrigger
	} from '#lib/stores/index.js';
	import { tryCrewScope, type CrewScope } from '#lib/crewScope.js';
	import { crewLabel, crewTooltip } from '#lib/crew-display-name.js';
	import { chatAsText, chatTurns, crewThreads, detailsLine } from '#lib/chat-view.js';
	import { groupConversations, onBus, withPending, type Conversation, type PendingAsk } from '#lib/conversation-group.js';
	import { threadStartedAt } from '#lib/stores/discussions.js';
	import { openRef, withOpen } from '#lib/conversation-url.js';
	import { scopeKeyOf, scopeSwitches } from '#lib/thread-scope.js';
		import { formatTimestamp } from '#lib/discussion-timing.js';
	import { ConversationDownload, CopyIcon, HoverActions, Markdown } from '#lib/components/common/index.js';
	import { copyText } from '#lib/clipboard.js';
	import { rowActions } from '#lib/row-actions.js';
	import { mootQuery } from '#lib/moot-open.js';
	import type { HoverAction } from '#lib/hover-actions.js';
	import { CrewBadge, DetailHeader, ListCard, ListDetailLayout, ThreadStatus } from '#lib/components/layout/index.js';
	import { browserTimeZone, conversationIds, exportHref, threadConversationId } from '#lib/conversation-export.js';
	import { conversationTitle, runState } from '#lib/conversation-actions.js';
	import type { ErasureReport } from '#lib/conversation-actions-client.js';
	import { fetchConversationState, isActive, queuedQuestions, runFromState, statusFromState, waitingText } from '#lib/conversation-state.js';
	import type { ConversationState } from '#lib/types/bus.js';
	import { page } from '$app/state';
	import { EveryoneBar, AskBox, ConversationActions, OutsideFilterNote, ThreadDeleteDialog, ErasureReport as ErasureReportPanel, FilterBar } from '#lib/components/conversations/index.js';
	import type { Live } from '#lib/components/conversations/AskBox.svelte';
	import { AskRefused } from '#lib/ask-client.js';
	import { fetchTurns, isNameless, listDoorConversations, withListed, type DoorConversation, type TurnView } from '#lib/door-conversations.js';
	import {
		firstHit,
		highlight,
		emptyBecauseOfFilter,
		NO_FILTER,
		matchesFilter,
		snippet
	} from '#lib/conversation-filter.js';
	import { createListFilter } from '#lib/list-filter.svelte.js';
	import { askerLabel, clearEveryoneView, readEveryoneView, writeEveryoneView } from '#lib/everyone-view.js';


	// The crew is the top-bar "Crew:" selector's, within the Moot chosen beside it.
	const selectedScope = $derived<CrewScope | null>($chosenScope);
	const signedIn = $derived(!!page.data.user);
	// The person may list every caller's conversations in this namespace (the door checks the right on each call).
	const mayListAll = $derived(signedIn && !!$mootDirectory.find((m) => m.namespace === selectedScope?.namespace)?.canListAll);

	// The filters and the search live in the URL query, so a link reproduces the view; a link with
	// none opens on the filter this viewer last chose.
	const listFilter = createListFilter('conversations', '/conversations');
	onMount(() => listFilter.restore());
	const filter = $derived(listFilter.filter);
	const setFilter = listFilter.set;

	// The conversations the crew's door lists for the signed-in person: their own, each with its
	// first question (what kmoot shows), and with a reason every caller's. The live feed shows only
	// what happens while the page is open, so this list is what names the conversations that began
	// before. A refusal of the door is shown in its words and never turned into an empty list.
	// What the door answered, with the crew it was asked about: another crew's answer is never read.
	const NOTHING_LISTED = { scope: '', own: [] as DoorConversation[], all: [] as DoorConversation[], error: '' };
	let fetched = $state(NOTHING_LISTED);
	let listVersion = $state(0);
	// The cross-person view, asked for one crew with a reason; it is open only for that crew, so
	// choosing another crew never sends the reason along.
	let allAsked = $state<{ scope: string; reason: string } | null>(null);
	const scopeKey = $derived(scopeKeyOf(selectedScope));
	const current = $derived(fetched.scope === scopeKey ? fetched : NOTHING_LISTED);
	const ownList = $derived(current.own);
	const allList = $derived(current.all);
	const listError = $derived(current.error);
	const viewer = $derived<string | undefined>(page.data.user?.username);
	function setAllAsked(next: { scope: string; reason: string } | null) {
		allAsked = next;
		writeEveryoneView(viewer, next);
	}
	// The view is kept for the browser session, so leaving the page and coming back does not close it.
	onMount(() => {
		allAsked = readEveryoneView(viewer);
	});
	// Choosing another crew ends the view: coming back to a crew asks for a reason again. Signing out forgets it.
	$effect(() => {
		if (!signedIn) {
			allAsked = null;
			clearEveryoneView();
			return;
		}
		if (scopeKey && allAsked && allAsked.scope !== scopeKey) setAllAsked(null);
	});
	/** The reason the cross-person view is open with, or null while the list shows only the person's own. */
	const allReason = $derived(allAsked && allAsked.scope === scopeKey && mayListAll ? allAsked.reason : null);
	let loadedList = 0;

	const mine = $derived<Set<string> | null>(signedIn && selectedScope ? new Set(ownList.map((c) => c.conversationId)) : null);
	const listed = $derived(allReason === null ? ownList : allList);
	// The owner is shown only in the Everyone's conversations view: on a person's own list every conversation is theirs.
	const ownerOf = $derived(new Map(allReason === null ? [] : listed.flatMap((c) => (c.owner ? [[c.conversationId, c.owner] as const] : []))));

	function refusalText(reason: unknown): string {
		return reason instanceof AskRefused ? reason.message : 'Could not list the conversations.';
	}

	async function readLists(scope: CrewScope, reason: string | null, run: number) {
		const [own, all] = await Promise.allSettled([
			listDoorConversations(fetch, scope),
			reason === null ? Promise.resolve<DoorConversation[]>([]) : listDoorConversations(fetch, scope, { reason })
		]);
		if (run !== loadedList) return;
		const refused = [own, all].find((r) => r.status === 'rejected');
		fetched = {
			scope: scopeKeyOf(scope),
			own: own.status === 'fulfilled' ? own.value : [],
			all: all.status === 'fulfilled' ? all.value : [],
			error: refused?.status === 'rejected' ? refusalText(refused.reason) : ''
		};
	}

	$effect(() => {
		$refreshTrigger;
		listVersion;
		const scope = selectedScope;
		const reason = allReason;
		const run = ++loadedList;
		if (!signedIn || !scope) {
			fetched = NOTHING_LISTED;
			return;
		}
		void readLists(scope, reason, run);
	});

	// One entry per conversation: a follow-up is a new thread under the same conversation id.
	// The open one is looked up among every conversation, so a link opens it whatever crew the
	// top-bar selector shows; the selector is only ever the person's own choice.
	// A question the crew has just taken is listed at once, from what the page knows, until the bus
	// shows its thread.
	let asks = $state<PendingAsk[]>([]);
	let turnsRead = $state<Map<string, readonly TurnView[]>>(new Map());
	const conversations = $derived(groupConversations(withListed(withPending($sortedThreads, asks), listed, selectedScope, turnsRead)));

	// The gateway's own stream feeds the stand-in its answer and state; a stand-in the bus now shows is dropped.
	$effect(() => {
		const current = live;
		const id = askedId;
		const known = untrack(() => asks);
		const kept = known.filter((a) => !onBus(a, $sortedThreads));
		const next = current && id ? kept.map((a) => (a.conversationId === id && (a.answer !== current.answer.answer || a.state !== current.answer.phase) ? { ...a, answer: current.answer.answer, state: current.answer.phase } : a)) : kept;
		if (next.length !== known.length || next.some((a, i) => a !== known[i])) asks = next;
	});
	const chats = $derived(
		crewThreads(conversations, selectedScope)
			.filter((t) => chatTurns(t.messages).length > 0 && !isNameless(t))
			.filter((t) => matchesFilter(t, filter, mine))
	);

	// The open conversation is followed by its id when it has one, so it stays open when the
	// stand-in for a just-asked question gives way to the crew's own thread.
	let selectedThreadId = $state<string | null>(null);
	let selectedConversation = $state<string | null>(null);
	const selected = $derived(
		(selectedThreadId ? conversations.find((c) => c.threadIds.includes(selectedThreadId ?? '')) : undefined) ??
			(selectedConversation ? conversations.find((c) => threadConversationId(c) === selectedConversation) : undefined)
	);

	// The open conversation is in the address (?conversation=<id>): a link shares it and a reload
	// keeps it. The address is read again whenever it changes, once the conversation has loaded.
	const wanted = $derived(openRef(new URLSearchParams(page.url.search)));
	// The one a top-bar switch closed: the address may still name it for a moment, and it is not asked for.
	let dismissed = $state('');
	const wantedKey = $derived.by(() => {
		const key = wanted.conversation ?? wanted.thread ?? '';
		return key === dismissed ? '' : key;
	});
	let appliedFromUrl = '';
	$effect(() => {
		const key = wantedKey;
		if (key === '' || key === appliedFromUrl) return;
		const found = conversations.find((c) => (wanted.conversation ? threadConversationId(c) === wanted.conversation : c.threadIds.includes(wanted.thread ?? '')));
		if (!found) return;
		appliedFromUrl = key;
		openConversation(found, true);
	});

	// A conversation the filter would not list stays open, with a note and a way to clear the filter.
	const outsideFilter = $derived(!!selected && !chats.some((c) => c.threadId === selected.threadId));

	function showAll() {
		setFilter(NO_FILTER);
	}

	function showInUrl(item: { conversationId?: string; threadId: string } | null) {
		const next = withOpen(new URLSearchParams(page.url.search), item);
		appliedFromUrl = item ? (item.conversationId ?? item.threadId) : '';
		const query = next.toString();
		void goto(resolve('/conversations') + (query ? `?${query}` : ''), { replace: true, reset: false });
	}
	const turns = $derived(selected ? chatTurns(selected.messages) : []);
	// Worked out from the two names, not from `selected`, which is rebuilt whenever a read arrives: an
	// equal scope must stay the same value, or the effects that read the conversation run again for ever.
	const openNamespace = $derived(selected?.namespace);
	const openCrew = $derived(selected?.crew);
	const selectedScopeOfThread = $derived(tryCrewScope(openNamespace, openCrew));
	const selectedConversationId = $derived(selected ? threadConversationId(selected) : undefined);

	// A new conversation: the question field at the bottom starts one with the selected crew; the
	// conversation opens as soon as the bus shows it, and its answer arrives live like any other.
	let starting = $state(false);
	let live = $state<Live | null>(null);
	let askedId = $state<string | null>(null);
	let openedFor: string | null = null;
	// The exchange in flight is shown only under the crew it was asked of.
	const shownLive = $derived(live && scopeKeyOf(live.askedOf) === scopeKey ? live : null);

	$effect(() => {
		if (!askedId || openedFor === askedId) return;
		if (selectedConversationId === askedId) {
			openedFor = askedId;
			return;
		}
		const found = conversations.find((c) => threadConversationId(c) === askedId);
		if (!found) return;
		openedFor = askedId;
		openConversation(found);
	});

	// The crew has taken a question: list it at once, open it, and put it in the address.
	// The question belongs to the crew it was sent to, whichever crew the top bar shows by now. A new
	// question for a crew the person has since left is listed there and not opened here.
	function asked(id: string, question: string, requestedAt?: string) {
		const askedOf = live?.askedOf;
		if (!askedOf) return;
		const fresh: PendingAsk = { conversationId: id, question, namespace: askedOf.namespace, crew: askedOf.crew, askedAt: requestedAt ?? new Date().toISOString(), state: 'working' };
		asks = [...asks.filter((a) => a.conversationId !== id || a.question !== question), fresh];
		if (shownLive || selectedConversation === id) askedId = id;
		listVersion++;
	}

	// The crew a new conversation goes to: the one chosen in the top bar.
	const newScope = $derived<CrewScope | null>(selectedScope);

	function startNew() {
		selectedThreadId = null;
		selectedConversation = null;
		askedId = null;
		live = null;
		erasure = null;
		starting = true;
		showInUrl(null);
		void askBox?.focusField();
	}

	// The one way a conversation opens: by a click, by the address, or because the person just asked it.
	function openConversation(item: Conversation, fromUrl = false) {
		selectedThreadId = item.threadId;
		selectedConversation = threadConversationId(item) ?? null;
		dismissed = '';
		starting = false;
		erasure = null;
		if (!fromUrl) showInUrl({ conversationId: threadConversationId(item), threadId: item.threadId });
	}

	function selectChat(item: Conversation) {
		live = null;
		openConversation(item);
	}

	// Switching the top bar to another crew closes what does not belong to it. A conversation a link
	// names stays open under whatever crew the selector first shows.
	const switchedScope = scopeSwitches();
	function leaveScope(scope: CrewScope) {
		askedId = null;
		live = null;
		erasure = null;
		// A link's conversation that has not arrived yet is given up too.
		const open = selectedConversation ?? selectedThreadId ?? wantedKey;
		if (!open || (selected && crewThreads([selected], scope).length > 0)) return;
		selectedThreadId = null;
		selectedConversation = null;
		showInUrl(null);
		dismissed = open;
	}
	$effect(() => {
		const scope = selectedScope;
		untrack(() => {
			if (switchedScope(scope) && scope) leaveScope(scope);
		});
	});

	// A deleted conversation leaves the list at once. When it was the open one, the page says what was removed.
	let erasure = $state<{ report: ErasureReport; question: string } | null>(null);
	// A new conversation: nothing selected or in flight, so the question field sits in the middle of the pane;
	// once a conversation is open or the first question is sent it returns to the bottom.
	const centred = $derived(signedIn && !!newScope && !selected && !shownLive && !erasure);

	// With nothing chosen and none in the address, the newest conversation opens, as the newest thread does on
	// Discussions. A new conversation, an erasure notice and a question in flight keep the pane as it is.
	const nothingChosen = $derived(!selected && !starting && !shownLive && !erasure && !askedId && !wantedKey);
	// The newest conversation is picked once the door's list for the chosen crew has been read.
	const listReady = $derived(!(signedIn && selectedScope) || fetched.scope === scopeKey);
	$effect(() => {
		const newest = nothingChosen && listReady ? chats[0] : undefined;
		if (newest) untrack(() => openConversation(newest));
	});

	function deleted(report: ErasureReport, item: Conversation | undefined = selected) {
		const wasOpen = !!item && item === selected;
		forgetThreads([...(report.threads ?? []), ...(item?.threadIds ?? [])]);
		listVersion++;
		asks = asks.filter((a) => a.conversationId !== report.conversationId);
		if (!wasOpen) return;
		erasure = { report, question: item ? conversationTitle(item) : '' };
		selectedThreadId = null;
		selectedConversation = null;
		showInUrl(null);
	}

	// The icon bars: one on every message (copy; edit for a question of the person's own) and one on every list row.
	let askBox = $state<{ fill: (text: string) => Promise<void>; focusField: () => Promise<void> } | null>(null);

	function messageActions(turn: { from: string; text: string }): HoverAction[] {
		const actions: HoverAction[] = [{ label: 'Copy message', id: 'copy-message', icon: 'copy', run: () => copyText(turn.text) }];
		if (turn.from === 'you' && signedIn) actions.push({ label: 'Edit question', id: 'edit-question', icon: 'edit', run: () => void askBox?.fill(turn.text) });
		return actions;
	}

	let deletingRow = $state<Conversation | null>(null);

	const rowActionsOf = (t: Conversation) => rowActions(t, conversationTitle(t), { canDelete: signedIn, ondelete: () => { deletingRow = t; } });

	// The conversations ticked in the list, for a download of several. A download is for one crew,
	// so ticking is offered when a crew is selected.
	let ticked = $state<Record<string, boolean>>({});
	const tickedIds = $derived(conversationIds(chats.filter((t) => ticked[t.threadId])));
	const exportEndpoint = resolve('/api/kubemoot/conversation-export');

	function tick(threadId: string, on: boolean) {
		ticked = { ...ticked, [threadId]: on };
	}

	const downloadHref = $derived(
		selectedConversationId ? exportHref(exportEndpoint, selectedScopeOfThread, [selectedConversationId], browserTimeZone()) : null
	);

	let copiedConversation = $state(false);

	async function copyConversation() {
		await navigator.clipboard.writeText(chatAsText(turns, $showChatDetails));
		copiedConversation = true;
		setTimeout(() => (copiedConversation = false), 2000);
	}

	// What an empty list says is the truth: a filter, a refusal of the door (shown above the list), or nothing yet.
	const noConversations = $derived(emptyBecauseOfFilter(filter, 'conversations') ?? (listError ? '' : 'No conversations yet.'));

	// Where the open conversation stands, read from the crew's gateway: it covers a conversation
	// running elsewhere and a question still waiting in the queue, which the messages here cannot.
	// It is read again while anything is in flight, after a stop, pause or resume, and when the
	// thread gains a message; a gateway that cannot say leaves the page to go by its messages.
	let read = $state<{ id: string; state: ConversationState | null } | null>(null);
	let stateTick = $state(0);
	const convState = $derived(read && read.id === selectedConversationId ? read.state : null);
	const run = $derived(convState ? runFromState(convState) : runState(selected));

	/** The reason to give when the open conversation is another caller's: only the cross-person view reads one. */
	function reasonFor(id: string): string | undefined {
		return allReason !== null && !mine?.has(id) ? allReason : undefined;
	}

	const stateKey = $derived(`${selectedConversationId ?? ''}|${selected?.messages.length ?? 0}|${stateTick}`);

	$effect(() => {
		const scope = selectedScopeOfThread;
		const id = selectedConversationId;
		if (!signedIn || !scope || !id || !stateKey) return;
		let cancelled = false;
		let timer: ReturnType<typeof setTimeout> | undefined;
		const poll = async () => {
			const state = await fetchConversationState(fetch, scope, id, reasonFor(id));
			if (cancelled) return;
			read = { id, state };
			if (isActive(state)) timer = setTimeout(() => void poll(), 4000);
		};
		void poll();
		return () => {
			cancelled = true;
			clearTimeout(timer);
		};
	});

	const queued = $derived(queuedQuestions(convState));
	const shownStatus = (t: { status: string; threadId: string }) =>
		selected && t.threadId === selected.threadId ? statusFromState(convState, t.status) : t.status;
	const waiting = $derived.by(() => {
		if (!run.running) return '';
		if (run.stopRequested) return 'Stopping...';
		if (run.paused) return 'Paused. Resume it from the menu to continue.';
		return run.queuedOnly ? '' : 'The crew is working on an answer...';
	});

	// The turns of the open conversation come from the door: the live feed holds only what happened
	// while the page was open. They are read again when the crew's state says a turn finished.
	const finishedTurns = $derived(convState?.turns.filter((t) => t.state === 'finished' || t.state === 'stopped').length ?? 0);
	$effect(() => {
		const scope = selectedScopeOfThread;
		const id = selectedConversationId;
		finishedTurns;
		if (!signedIn || !scope || !id || !listed.some((c) => c.conversationId === id)) return;
		let cancelled = false;
		void fetchTurns(fetch, scope, id, reasonFor(id)).then((turns) => {
			if (cancelled || !turns) return;
			turnsRead = new Map(untrack(() => turnsRead)).set(id, turns);
		});
		return () => {
			cancelled = true;
		};
	});

	onMount(() => {
		initDiscussions();
	});
</script>

<ListDetailLayout route="/conversations" detailOpen={!!selected || starting || !!shownLive || !!erasure}>
	{#snippet titleActions()}
		{#if signedIn}
			<button type="button" class="new-btn" aria-label="New conversation" onclick={startNew} use:tooltip={ACTIONS.newConversation}>
				<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" aria-hidden="true"><line x1="12" y1="5" x2="12" y2="19" /><line x1="5" y1="12" x2="19" y2="12" /></svg>
			</button>
		{/if}
	{/snippet}
	{#snippet list()}
		<FilterBar {filter} {signedIn} loaded={$sortedThreads.length} onchange={setFilter} error={listError} extraCount={allReason === null ? 0 : 1}>
			{#snippet extra()}
				{#if mayListAll && allReason === null}
					<EveryoneBar reason={null} onapply={(reason) => setAllAsked({ scope: scopeKey, reason })} onclear={() => setAllAsked(null)} />
				{/if}
			{/snippet}
			{#snippet pinned()}
				{#if mayListAll && allReason !== null}
					<EveryoneBar reason={allReason} onapply={(reason) => setAllAsked({ scope: scopeKey, reason })} onclear={() => setAllAsked(null)} />
				{/if}
			{/snippet}
		</FilterBar>
		{#if selectedScope && tickedIds.length > 0}
			<div class="download-row"><ConversationDownload scope={selectedScope} ids={tickedIds} endpoint={exportEndpoint} /></div>
		{/if}
		{#if chats.length === 0 && noConversations}
			<p class="hint">{noConversations}</p>
		{/if}
		{#each chats as t (t.threadId)}
			<ListCard selected={selected?.threadId === t.threadId} onopen={() => selectChat(t)} actions={rowActionsOf(t)}>
				{#snippet leading()}
					{#if selectedScope && threadConversationId(t)}
						<input type="checkbox" aria-label="Select this conversation for download" checked={!!ticked[t.threadId]} onchange={(e) => tick(t.threadId, e.currentTarget.checked)} />
					{:else if selectedScope}
						<span class="tick-space"></span>
					{/if}
				{/snippet}
				{#snippet head()}
					{#if t.namespace && t.crew}
						<CrewBadge label={crewLabel($crewDirectory, t.namespace, t.crew ?? '')} title={crewTooltip($crewDirectory, t.namespace, t.crew ?? '')} />
					{:else}
						<span></span>
					{/if}
					<ThreadStatus status={shownStatus(t)} />
				{/snippet}
				{#each highlight(filter.q ? snippet(firstHit(t, filter.q) ?? conversationTitle(t), filter.q) : conversationTitle(t), filter.q) as piece, i (i)}{#if piece.hit}<mark>{piece.text}</mark>{:else}{piece.text}{/if}{/each}
				{#snippet foot()}
					{@const owner = ownerOf.get(threadConversationId(t) ?? '')}
					{#if owner}<span class="owner">Owner {owner}</span>{:else}<span></span>{/if}
					<span title={threadStartedAt(t)}>{formatTimestamp(threadStartedAt(t))}</span>
				{/snippet}
			</ListCard>
		{/each}
	{/snippet}

	{#snippet detail()}
		{#if selected}
			{#if outsideFilter}<OutsideFilterNote onshowall={showAll} />{/if}
			<DetailHeader>
				{#if selected.crew}
					<CrewBadge label={crewLabel($crewDirectory, selected.namespace, selected.crew)} title={crewTooltip($crewDirectory, selected.namespace, selected.crew)} />
				{/if}
				<ThreadStatus status={shownStatus(selected)} />
				{#if ownerOf.get(selectedConversationId ?? '')}<span class="owner">Owner {ownerOf.get(selectedConversationId ?? '')}</span>{/if}
				{#snippet actions()}
					<button class="action-btn" use:tooltip={ACTIONS.copyConversation} onclick={copyConversation} aria-label="Copy conversation"><CopyIcon done={copiedConversation} /></button>
					<ConversationActions
						scope={selectedScopeOfThread}
						conversationId={selectedConversationId}
						question={conversationTitle(selected)}
						running={run}
						oncontrolled={() => stateTick++}
						copyText={() => chatAsText(turns, $showChatDetails)}
						showDetails={$showChatDetails}
						ontoggledetails={() => showChatDetails.toggle()}
						{downloadHref}
						discussionHref={resolve('/discussions') + mootQuery({ threadId: selected.latestThreadId })}
						ondeleted={deleted}
					/>
				{/snippet}
			</DetailHeader>
		{/if}

		<div class="conversation" class:centred>
			<div class="chat-timeline">
				{#if erasure}
					<ErasureReportPanel report={erasure.report} question={erasure.question} ondismiss={() => (erasure = null)} />
				{:else if selected}
					{@const asker = askerLabel(ownerOf.get(selectedConversationId ?? ''), !!mine?.has(selectedConversationId ?? ''))}
					{#each turns as turn (turn.id)}
						<div class="bubble {turn.from} has-hover-actions" id="message-{turn.id}" tabindex="-1">
							{#if !turn.stopped}<HoverActions actions={messageActions(turn)} label="Message actions" />{/if}
							<div class="bubble-head">
								<span class="who">{turn.from === 'you' ? asker : crewLabel($crewDirectory, selected.namespace, selected.crew ?? '') || 'Crew'}</span>
								<span class="when">{formatTimestamp(turn.timestamp)}</span>
							</div>
							{#if turn.stopped}
								<div class="stopped"><strong>Stopped</strong> <span>You stopped this turn; the crew did not answer.</span></div>
							{:else if turn.from === 'crew'}
								<div class="markdown"><Markdown bare breaks source={turn.text} /></div>
								{#if $showChatDetails && detailsLine(turn.details)}
									<div class="answer-details">{detailsLine(turn.details)}</div>
								{/if}
							{:else}
								<div class="plain">{turn.text}</div>
							{/if}
						</div>
					{/each}
					{#each queued as q, i (i)}
						<div class="bubble you queued-bubble">
							<div class="bubble-head"><span class="who">{asker}</span></div>
							<div class="plain">{q.question}</div>
							<div class="queued-note">{waitingText(q.ahead)}</div>
						</div>
					{/each}
					{#if waiting}
						<div class="waiting">{waiting}</div>
					{/if}
				{:else if shownLive}
					<div class="bubble you has-hover-actions"><HoverActions actions={messageActions({ from: 'you', text: shownLive.question })} label="Message actions" /><div class="bubble-head"><span class="who">You</span></div><div class="plain">{shownLive.question}</div></div>
					<div class="bubble crew has-hover-actions">
						{#if shownLive.answer.answer}<HoverActions actions={messageActions({ from: 'crew', text: shownLive.answer.answer })} label="Message actions" />{/if}
						<div class="bubble-head"><span class="who">{newScope ? crewLabel($crewDirectory, newScope.namespace, newScope.crew) : 'Crew'}</span></div>
						{#if shownLive.answer.answer}
							<div class="markdown"><Markdown bare breaks source={shownLive.answer.answer} /></div>
						{:else if shownLive.answer.stopped}
							<div class="stopped"><strong>Stopped</strong> <span>You stopped this turn; the crew did not answer.</span></div>
						{:else if shownLive.answer.phase === 'error'}
							<div class="error" role="alert">{shownLive.answer.error}</div>
						{:else}
							<div class="waiting">The crew is working on an answer{shownLive.answer.agents.length ? ` (${shownLive.answer.agents.join(', ')})` : ''}...</div>
						{/if}
					</div>
				{:else}
					{#if !signedIn}
						<div class="empty-state"><p>Sign in to ask the crew.</p></div>
					{:else if !newScope}
						<div class="empty-state"><p>There is no crew to ask. Choose a Moot and a crew in the top bar.</p></div>
					{/if}
				{/if}
			</div>

			{#if signedIn && !erasure}
				<div class="ask-bar" class:centred>
					{#if centred && newScope}
						<h2 class="ask-heading" id="ask-heading">Ask the {crewLabel($crewDirectory, newScope.namespace, newScope.crew)} crew</h2>
					{/if}
					<AskBox
						bind:this={askBox}
						scope={selected ? selectedScopeOfThread : newScope}
						conversationId={selectedConversationId}
						bind:live
						focus={starting}
						large={centred}
						labelledby={centred ? 'ask-heading' : undefined}
						onAsked={asked}
					/>
					{#if centred && newScope}
						<p class="ask-note">Your question starts a new conversation.</p>
					{/if}
				</div>
			{/if}
		</div>
	{/snippet}
</ListDetailLayout>

{#if deletingRow}
	{@const target = deletingRow}
	<ThreadDeleteDialog
		thread={target}
		title={conversationTitle(target)}
		onclose={() => (deletingRow = null)}
		ondeleted={(report) => {
			deletingRow = null;
			deleted(report, target);
		}}
	/>
{/if}

<style>
	.queued-note { margin-top: 0.3rem; color: var(--color-text-muted); font-size: 0.78rem; }
	.stopped { color: var(--color-text-muted); font-size: 0.85rem; }
	.stopped strong { color: var(--color-text); font-weight: 600; margin-right: 0.35rem; }
	.hint { color: var(--color-text-muted); font-size: 0.85rem; }
	.owner { color: var(--color-text-muted); font-size: 0.7rem; font-family: var(--font-mono); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
	.new-btn {
		display: flex; align-items: center; justify-content: center; width: 32px; height: 32px; flex-shrink: 0;
		background: var(--color-primary); border: 1px solid var(--color-primary); border-radius: 0.375rem; cursor: pointer; color: white;
	}
	.new-btn:hover { filter: brightness(1.1); }
	.download-row { display: flex; }
	.tick-space { display: inline-block; width: 13px; flex-shrink: 0; }

	.conversation { flex: 1; min-height: 0; display: flex; flex-direction: column; }
	.chat-timeline { flex: 1; overflow-y: auto; padding: 1rem 0 0.25rem; display: flex; flex-direction: column; gap: 0.75rem; }
	.empty-state { margin: auto; color: var(--color-text-muted); display: flex; flex-direction: column; align-items: center; gap: 0.5rem; }
		/* The icon bar floats over the bubble's top edge, so it never covers the text. */
	.bubble { --hover-actions-top: -0.9rem; --hover-actions-right: 0.6rem; position: relative; border-radius: 0.6rem; padding: 0.6rem 0.9rem; border: 1px solid var(--color-border); min-width: 0; overflow-wrap: anywhere; }
	.bubble.you { align-self: flex-end; max-width: 75%; background: var(--color-bg-tertiary); }
	.bubble.crew { align-self: flex-start; max-width: 90%; background: var(--color-bg-secondary); }
	.bubble-head { display: flex; gap: 0.75rem; font-size: 0.7rem; color: var(--color-text-muted); margin-bottom: 0.3rem; }
	.who { font-weight: 600; }
	.plain { white-space: pre-wrap; overflow-wrap: anywhere; }
	/* The crew's answer is markdown: lists stay inside the bubble and long lines and code wrap. */
	.markdown :global(p) { margin: 0 0 0.5rem; }
	.markdown :global(> :last-child) { margin-bottom: 0; }
	.markdown :global(ul), .markdown :global(ol) { margin: 0 0 0.5rem; padding-left: 1.4rem; }
	.markdown :global(li) { margin: 0.1rem 0; }
	.markdown :global(pre) { max-width: 100%; overflow-x: auto; padding: 0.5rem; border-radius: 0.3rem; background: var(--color-bg-tertiary); }
	.markdown :global(code) { font-family: var(--font-mono); font-size: 0.85em; }
	.markdown :global(table) { display: block; max-width: 100%; overflow-x: auto; border-collapse: collapse; }
	.markdown :global(th), .markdown :global(td) { border: 1px solid var(--color-border); padding: 0.2rem 0.5rem; }
	.answer-details { margin-top: 0.4rem; font-size: 0.72rem; color: var(--color-text-muted); font-family: var(--font-mono); }
	.waiting { color: var(--color-text-muted); font-size: 0.85rem; align-self: flex-start; }
	.error { color: var(--color-error); font-size: 0.85rem; }

	.ask-bar { padding-top: 0.6rem; border-top: 1px solid var(--color-border); }
	.conversation.centred .chat-timeline { display: none; }
	.ask-bar.centred { margin: auto; width: min(42rem, 100%); padding-top: 0; border-top: none; }
	.ask-heading { margin: 0 0 0.75rem; font-size: 1.3rem; font-weight: 600; text-align: center; }
	.ask-note { margin: 0.5rem 0 0; text-align: center; font-size: 0.8rem; color: var(--color-text-muted); }
	mark { background: var(--color-warning); color: var(--color-on-warning); border-radius: 0.15rem; }
</style>
