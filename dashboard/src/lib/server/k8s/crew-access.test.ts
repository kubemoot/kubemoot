// @vitest-environment node
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({
	items: [] as { metadata?: { namespace?: string } }[],
	saFails: false,
	discovery: false,
	review: async (_ns: string, _attrs?: Record<string, unknown>): Promise<unknown> => ({ status: { allowed: true } }),
	inFlight: 0,
	maxInFlight: 0
}));
vi.mock('../mode.js', () => ({ crewNamespaceDiscovery: () => mocks.discovery }));
vi.mock('./client.js', () => ({
	getServiceAccountCustomObjectsApi: () => ({
		listClusterCustomObject: async () => {
			if (mocks.saFails) throw new Error('forbidden');
			return { items: mocks.items };
		}
	}),
	getAuthorizationApi: () => ({
		createSelfSubjectAccessReview: async ({ body }: { body: { spec: { resourceAttributes: { namespace: string } & Record<string, unknown> } } }) => {
			mocks.inFlight++;
			mocks.maxInFlight = Math.max(mocks.maxInFlight, mocks.inFlight);
			try {
				return await mocks.review(body.spec.resourceAttributes.namespace, body.spec.resourceAttributes);
			} finally {
				mocks.inFlight--;
			}
		}
	})
}));

import { REVIEW_CONCURRENCY, crewNamespaces, mayGetCrews, mayListAcrossNamespaces, mayListConversations, readableNamespaces } from './crew-access';

const byName = (a: string, b: string) => a.localeCompare(b);

beforeEach(() => {
	mocks.items = [];
	mocks.saFails = false;
	mocks.discovery = false;
	mocks.review = async () => ({ status: { allowed: true } });
	mocks.inFlight = 0;
	mocks.maxInFlight = 0;
});

describe('crewNamespaces', () => {
	it('reads no bus and no Crew list unless the chart granted it', async () => {
		mocks.items = [{ metadata: { namespace: 'listed' } }];
		expect(await crewNamespaces()).toEqual([]);
	});

	it('is each namespace that holds a Crew once, skipping items with none, when granted', async () => {
		mocks.discovery = true;
		mocks.items = [{ metadata: { namespace: 'a' } }, { metadata: { namespace: 'b' } }, { metadata: { namespace: 'b' } }, {}, { metadata: {} }];
		expect((await crewNamespaces()).sort(byName)).toEqual(['a', 'b']);
	});

	it('is empty, and says so in the log, when the list fails', async () => {
		const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
		mocks.discovery = true;
		mocks.saFails = true;
		expect(await crewNamespaces()).toEqual([]);
		expect(warn).toHaveBeenCalledWith(expect.stringContaining('A source of crew namespaces failed'));
		warn.mockRestore();
	});
});

describe('mayGetCrews', () => {
	it('is true only for a plain yes', async () => {
		expect(await mayGetCrews('a')).toBe(true);
		for (const answer of [{ status: { allowed: false } }, { status: {} }, {}, { status: { allowed: 'true' } }]) {
			mocks.review = async () => answer;
			expect(await mayGetCrews('a')).toBe(false);
		}
	});

	it('is false when the review fails', async () => {
		mocks.review = async () => {
			throw new Error('401');
		};
		expect(await mayGetCrews('a')).toBe(false);
	});
});

describe('mayListConversations', () => {
	it('asks for list on the conversations of crews in that namespace, and is true only for a plain yes', async () => {
		let asked: Record<string, unknown> | undefined;
		mocks.review = async (_ns, attrs) => {
			asked = attrs;
			return { status: { allowed: true } };
		};
		expect(await mayListConversations('team-a')).toBe(true);
		expect(asked).toMatchObject({ namespace: 'team-a', verb: 'list', group: 'kubemoot.ai', resource: 'crews', subresource: 'conversations' });
		mocks.review = async () => ({ status: { allowed: false } });
		expect(await mayListConversations('team-a')).toBe(false);
	});

	it('is false when the review fails', async () => {
		vi.spyOn(console, 'warn').mockImplementation(() => undefined);
		mocks.review = async () => {
			throw new Error('401');
		};
		expect(await mayListConversations('team-a')).toBe(false);
	});
});

describe('mayListAcrossNamespaces', () => {
	it('asks for list on Crews with no namespace, and is true only for a plain yes', async () => {
		let asked: Record<string, unknown> | undefined;
		mocks.review = async (_ns, attrs) => {
			asked = attrs;
			return { status: { allowed: true } };
		};
		expect(await mayListAcrossNamespaces()).toBe(true);
		expect(asked).toMatchObject({ namespace: '', verb: 'list', group: 'kubemoot.ai', resource: 'crews' });
		mocks.review = async () => ({ status: { allowed: false } });
		expect(await mayListAcrossNamespaces()).toBe(false);
	});

	it('is false when the review fails', async () => {
		vi.spyOn(console, 'warn').mockImplementation(() => undefined);
		mocks.review = async () => {
			throw new Error('401');
		};
		expect(await mayListAcrossNamespaces()).toBe(false);
	});
});

describe('readableNamespaces', () => {
	it('keeps the namespaces reviewed as allowed, and drops one whose review failed', async () => {
		mocks.review = async (ns) => {
			if (ns === 'broken') throw new Error('boom');
			return { status: { allowed: ns !== 'denied' } };
		};
		expect(await readableNamespaces(['ok', 'denied', 'broken'])).toEqual(new Set(['ok']));
	});

	it('reviews only a few at a time', async () => {
		mocks.review = async () => {
			await new Promise((r) => setTimeout(r, 1));
			return { status: { allowed: true } };
		};
		const names = Array.from({ length: REVIEW_CONCURRENCY * 3 }, (_, i) => `ns-${i}`);
		expect((await readableNamespaces(names)).size).toBe(names.length);
		expect(mocks.maxInFlight).toBeLessThanOrEqual(REVIEW_CONCURRENCY);
	});

	it('reviews nothing for no namespaces', async () => {
		expect(await readableNamespaces([])).toEqual(new Set());
	});
});
