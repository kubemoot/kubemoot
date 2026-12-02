// The facts of a crew's memory as the Crew memory page reads them, from the crew's door.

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
	return {
		namespace,
		crew,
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
