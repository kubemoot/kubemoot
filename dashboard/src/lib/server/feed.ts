// The live feed the dashboard reads as the user "observer" of the cluster account.
//
// Each namespace account exports kubemoot.discuss.<ns>.>, kubemoot.lifecycle.<ns>.> and
// kubemoot.chat.<ns>.>; the cluster account imports them as from.<ns>.kubemoot.<kind>.<ns>.>.
// The observer may subscribe to from.> and nothing else. Everything the rest of the app parses
// (lib/types/bus.ts, crewScope.ts, stores/discussions.ts) keeps seeing the original subject,
// so this module maps in both directions and rejects what is not a feed message.

/** The subject families a namespace account exports to the cluster account. */
export const FEED_KINDS: readonly string[] = ['discuss', 'lifecycle', 'chat'];

const FEED_PREFIX = 'from';
const ROOT = 'kubemoot';

/** True for a subject token that is a wildcard. */
const isWildcard = (token: string): boolean => token === '*' || token === '>';

/**
 * The subscriptions on the cluster account that carry the original subject filter, or null when
 * the filter is not one the feed serves (anything outside kubemoot.discuss, kubemoot.lifecycle
 * and kubemoot.chat). `kubemoot.>` is all three families. A literal namespace in the filter
 * narrows the subscription to that namespace's import.
 */
export function feedSubjects(filter: string): string[] | null {
	const tokens = filter.split('.');
	if (tokens[0] !== ROOT || tokens.length < 2 || tokens.some((t) => t === '')) return null;
	const [, kind, ...rest] = tokens;
	if (kind === '>') return rest.length === 0 ? FEED_KINDS.map((k) => `${FEED_PREFIX}.*.${ROOT}.${k}.>`) : null;
	const kinds = kind === '*' ? FEED_KINDS : FEED_KINDS.filter((k) => k === kind);
	if (kinds.length === 0 || rest.length === 0) return null;
	const namespace = isWildcard(rest[0]) ? '*' : rest[0];
	return kinds.map((k) => `${FEED_PREFIX}.${namespace}.${ROOT}.${k}.${rest.join('.')}`);
}

/**
 * The original subject of a feed message (from.<ns>.kubemoot.<kind>.<ns>...), or null when the
 * subject is not one: a wrong prefix, an unknown family, or an inner namespace that is not the
 * one the import came from.
 */
export function originalSubject(subject: string): string | null {
	const tokens = subject.split('.');
	if (tokens.length < 5 || tokens[0] !== FEED_PREFIX || tokens[2] !== ROOT) return null;
	if (!FEED_KINDS.includes(tokens[3]) || tokens[4] !== tokens[1]) return null;
	return tokens.slice(2).join('.');
}

/**
 * Whether a reply subject marks a JetStream delivery: some consumer aimed this message at the
 * subscription. A plain feed message has no reply or a request inbox; a JetStream delivery
 * carries $JS.ACK.... Such a message is not a live publish and is dropped.
 */
export function isConsumerDelivery(reply: string | undefined): boolean {
	return typeof reply === 'string' && reply.startsWith('$JS.ACK.');
}

/** One feed message as the app reads it, or undefined when it is not one. */
export function feedMessage(msg: { subject: string; reply?: string }): { subject: string } | undefined {
	if (isConsumerDelivery(msg.reply)) return undefined;
	const subject = originalSubject(msg.subject);
	return subject === null ? undefined : { subject };
}

/** The items of several sources as one stream, in arrival order; it ends when every source has. */
export async function* mergeSources<T>(sources: AsyncIterable<T>[]): AsyncGenerator<T> {
	const iterators = sources.map((s) => s[Symbol.asyncIterator]());
	const pending = new Map<number, Promise<{ i: number; r: IteratorResult<T> }>>();
	const arm = (i: number) => pending.set(i, iterators[i].next().then((r) => ({ i, r })));
	iterators.forEach((_, i) => arm(i));
	while (pending.size > 0) {
		const { i, r } = await Promise.race(pending.values());
		if (r.done) {
			pending.delete(i);
			continue;
		}
		arm(i);
		yield r.value;
	}
}
