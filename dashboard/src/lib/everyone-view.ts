// The cross-person view of the Conversations list ("Everyone's conversations"): the reason a person
// gave for it is kept for the browser session, so leaving the page and coming back does not close
// it. It is kept per signed-in person and per crew, and cleared on sign-out. Keeping it never skips
// the audit: every list load still sends the reason to the door.

export const EVERYONE_KEY = 'kubemoot-dashboard-everyone-view';

export interface EveryoneView {
	/** The crew the view is open for, as namespace/crew. */
	scope: string;
	reason: string;
}

function store(): Storage | null {
	try {
		return typeof sessionStorage === 'undefined' ? null : sessionStorage;
	} catch {
		return null;
	}
}

function parse(text: string | null): { user: string; view: EveryoneView } | null {
	if (!text) return null;
	try {
		const raw = JSON.parse(text) as Record<string, unknown>;
		const { user, scope, reason } = raw;
		if (typeof user !== 'string' || typeof scope !== 'string' || typeof reason !== 'string') return null;
		if (user === '' || scope === '' || reason === '') return null;
		return { user, view: { scope, reason } };
	} catch {
		return null;
	}
}

/** The view kept for this person, or null when none is kept, it is another person's, or storage is unavailable. */
export function readEveryoneView(user: string | undefined): EveryoneView | null {
	if (!user) return null;
	try {
		const kept = parse(store()?.getItem(EVERYONE_KEY) ?? null);
		return kept && kept.user === user ? kept.view : null;
	} catch {
		return null;
	}
}

/** Keeps the view for this person; a null view or no person forgets it. Does nothing when storage is unavailable. */
export function writeEveryoneView(user: string | undefined, view: EveryoneView | null): void {
	try {
		if (!view || !user) store()?.removeItem(EVERYONE_KEY);
		else store()?.setItem(EVERYONE_KEY, JSON.stringify({ user, ...view }));
	} catch {
		// The view still applies for this page; it is just not remembered.
	}
}

/** Forgets the view, as on sign-out. */
export function clearEveryoneView(): void {
	writeEveryoneView(undefined, null);
}

/**
 * Who asked a question of a conversation: "You" for the signed-in person's own conversation (or one
 * with no owner named), else the owner the door names, so another caller's question is never "You".
 */
export function askerLabel(owner: string | undefined, own: boolean): string {
	return owner && !own ? `Owner ${owner}` : 'You';
}
