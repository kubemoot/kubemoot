// A conversation belongs to exactly one namespace and crew. The Conversations and Discussions
// pages list, and keep open across a top-bar switch, only what belongs to the chosen one.

import type { CrewScope } from '#lib/crewScope.js';
import type { Thread } from '#lib/stores/discussions.js';

/** The one text for a scope; '' when none is chosen. */
export function scopeKeyOf(scope: CrewScope | null): string {
	return scope ? `${scope.namespace}/${scope.crew}` : '';
}

/** Whether the thread belongs to this namespace and crew, both matched exactly. A thread of unknown scope belongs to none. */
export function belongsTo(thread: Pick<Thread, 'namespace' | 'crew'>, scope: CrewScope): boolean {
	return thread.namespace === scope.namespace && thread.crew === scope.crew;
}

/**
 * Follows the chosen scope: each call answers whether it is a switch from one chosen crew to
 * another. The first choice is not a switch, so a link's conversation stays open while the top
 * bar settles.
 */
export function scopeSwitches(): (scope: CrewScope | null) => boolean {
	let last = '';
	return (scope) => {
		const key = scopeKeyOf(scope);
		if (!key) return false;
		const switched = last !== '' && last !== key;
		last = key;
		return switched;
	};
}
