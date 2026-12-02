// The facts of a crew's memory as the Crew memory page reads them, from the crew's door. A fact is
// in exactly one of three scopes: the Moot's (shared by every crew), the crew's, or the person's.

/** The scopes a fact can be in. */
export type MemoryScope = 'moot' | 'crew' | 'person';

function scopeOf(value: unknown): MemoryScope {
	return value === 'moot' || value === 'person' ? value : 'crew';
}

/** The text of a field, or '' when it is not text. */
function text(value: unknown): string {
	return typeof value === 'string' ? value : '';
}

/** One fact as the page reads it, or null for an entry that is not an object with a topic and key. */
export function toFact(namespace: string, crew: string, raw: unknown) {
	if (typeof raw !== 'object' || raw === null) return null;
	const f = raw as Record<string, unknown>;
	if (!text(f.topic) || !text(f.key)) return null;
	const learnedAt = text(f.learnedAt);
	const scope = scopeOf(f.scope);
	return {
		namespace,
		// A fact of the Moot belongs to no one crew.
		crew: scope === 'moot' ? '' : crew,
		scope,
		topic: text(f.topic),
		key: text(f.key),
		value: text(f.value),
		learnedBy: text(f.learnedBy),
		learnedAt,
		usedAt: text(f.usedAt) || learnedAt
	};
}

/** The facts of the gateway's answer, whether it is `{ facts }` or a bare list. */
export function factsOf(namespace: string, crew: string, body: unknown): NonNullable<ReturnType<typeof toFact>>[] {
	const list = Array.isArray(body) ? body : (body as { facts?: unknown } | null)?.facts;
	if (!Array.isArray(list)) return [];
	return list.flatMap((raw) => toFact(namespace, crew, raw) ?? []);
}
