// How a link opens one thread on the Discussions page: /discussions?thread=<id>. The page shows the
// live feed only, so the thread opens when the feed carries it.

export interface ThreadTarget {
	threadId: string;
}

/** The query that opens a thread on the Discussions page. */
export function mootQuery(target: ThreadTarget): string {
	return `?${new URLSearchParams({ thread: target.threadId }).toString()}`;
}

/** The query that opens a conversation on the Conversations page. */
export function conversationQuery(target: ThreadTarget & { conversationId: string }): string {
	return `?${new URLSearchParams({ conversation: target.conversationId, thread: target.threadId }).toString()}`;
}

/** The thread an address asks for, or null. */
export function requestedThread(search: string): ThreadTarget | null {
	const threadId = new URLSearchParams(search).get('thread');
	return threadId ? { threadId } : null;
}

/** A copy of the query with the open thread written in, or removed when nothing is open; other parameters stay. */
export function withThread(search: string, target: ThreadTarget | null): URLSearchParams {
	const next = new URLSearchParams(search);
	next.delete('thread');
	if (target) next.set('thread', target.threadId);
	return next;
}
