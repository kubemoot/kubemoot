import { describe, expect, it } from 'vitest';
import { feedMessage, feedSubjects, isConsumerDelivery, mergeSources, originalSubject } from './feed';

describe('feedSubjects', () => {
	it('maps kubemoot.> to the three imported families', () => {
		expect(feedSubjects('kubemoot.>')).toEqual([
			'from.*.kubemoot.discuss.>',
			'from.*.kubemoot.lifecycle.>',
			'from.*.kubemoot.chat.>'
		]);
	});

	it('maps one family, with and without a namespace', () => {
		expect(feedSubjects('kubemoot.discuss.>')).toEqual(['from.*.kubemoot.discuss.>']);
		expect(feedSubjects('kubemoot.discuss.alpha.>')).toEqual(['from.alpha.kubemoot.discuss.alpha.>']);
		expect(feedSubjects('kubemoot.chat.*.scout')).toEqual(['from.*.kubemoot.chat.*.scout']);
		expect(feedSubjects('kubemoot.*.alpha.>')).toHaveLength(3);
	});

	it.each(['', 'from.>', '>', 'kubemoot', 'kubemoot.discuss', 'kubemoot.streams.>', 'kubemoot..>', 'kubemoot.*', 'kubemoot.>.x', '$JS.API.>'])(
		'refuses %j, which is not feed',
		(filter) => {
			expect(feedSubjects(filter)).toBeNull();
		}
	);
});

describe('originalSubject', () => {
	it('strips from.<ns>. so consumers see the original subject', () => {
		expect(originalSubject('from.alpha.kubemoot.discuss.alpha.scout.general.t1')).toBe('kubemoot.discuss.alpha.scout.general.t1');
		expect(originalSubject('from.alpha.kubemoot.chat.alpha.scout')).toBe('kubemoot.chat.alpha.scout');
		expect(originalSubject('from.alpha.kubemoot.lifecycle.alpha.crew')).toBe('kubemoot.lifecycle.alpha.crew');
	});

	it.each([
		'kubemoot.discuss.alpha.scout.general.t1',
		'from.alpha.kubemoot.discuss',
		'from.alpha.other.discuss.alpha.x',
		'from.alpha.kubemoot.streams.alpha.x',
		'from.alpha.kubemoot.discuss.beta.scout.general.t1',
		'_INBOX.cluster.observer.abc'
	])('rejects %j', (subject) => {
		expect(originalSubject(subject)).toBeNull();
	});
});

describe('provenance', () => {
	it('drops a message a JetStream consumer aimed at the subscription', () => {
		expect(isConsumerDelivery('$JS.ACK.KUBEMOOT_DISCUSS.c1.1.2.3.1700000000.0')).toBe(true);
		expect(
			feedMessage({ subject: 'from.alpha.kubemoot.discuss.alpha.scout.general.t1', reply: '$JS.ACK.S.C.1.1.1.1.0' })
		).toBeUndefined();
	});

	it('keeps a plain publish, with or without a reply inbox', () => {
		expect(isConsumerDelivery(undefined)).toBe(false);
		expect(isConsumerDelivery('')).toBe(false);
		expect(isConsumerDelivery('_INBOX.x.1')).toBe(false);
		const subject = 'from.alpha.kubemoot.chat.alpha.scout';
		expect(feedMessage({ subject })).toEqual({ subject: 'kubemoot.chat.alpha.scout' });
		expect(feedMessage({ subject, reply: '_INBOX.x.1' })).toEqual({ subject: 'kubemoot.chat.alpha.scout' });
	});

	it('drops a subject that is not an import of the feed', () => {
		expect(feedMessage({ subject: 'kubemoot.chat.alpha.scout' })).toBeUndefined();
	});
});

describe('mergeSources', () => {
	async function* from<T>(items: T[]) {
		yield* items;
	}

	it('yields every item of every source and ends when all have', async () => {
		const seen: number[] = [];
		for await (const n of mergeSources([from([1, 2]), from([3]), from<number>([])])) seen.push(n);
		expect(seen.toSorted((a, b) => a - b)).toEqual([1, 2, 3]);
	});

	it('ends at once with no sources', async () => {
		const seen: unknown[] = [];
		for await (const n of mergeSources([])) seen.push(n);
		expect(seen).toEqual([]);
	});
});
