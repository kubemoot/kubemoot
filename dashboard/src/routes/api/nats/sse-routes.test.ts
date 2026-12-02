import { beforeEach, describe, expect, it, vi } from 'vitest';

const { getNatsConnection } = vi.hoisted(() => ({
	getNatsConnection: vi.fn()
}));
vi.mock('#lib/server/nats-client.js', () => ({
	getNatsConnection,
	sc: { decode: (data: Uint8Array) => new TextDecoder().decode(data) }
}));

import { GET as subscribeGET } from './subscribe/+server';

const encoder = new TextEncoder();
const decoder = new TextDecoder();

/** An async-iterable NATS source (subscription or consumer messages) driven by the test. */
function fakeSource(items: { subject: string; data: Uint8Array; reply?: string }[]) {
	let release: () => void = () => {};
	const stopped = new Promise<void>((resolve) => (release = resolve));
	return {
		unsubscribe: vi.fn(() => release()),
		close: vi.fn(async () => release()),
		async *[Symbol.asyncIterator]() {
			yield* items;
			await stopped;
		}
	};
}

type Handler = (event: { url: URL }) => Response | Promise<Response>;

async function open(handler: Handler, query: string) {
	const response = await handler({
		url: new URL(`http://dashboard/api${query}`)
	});
	return (response.body as ReadableStream<Uint8Array>).getReader();
}

async function readEvent(reader: ReadableStreamDefaultReader<Uint8Array>) {
	const { value } = await reader.read();
	return JSON.parse(decoder.decode(value).replace(/^data: /, ''));
}

beforeEach(() => {
	getNatsConnection.mockReset();
});

describe('GET /api/nats/subscribe', () => {
	it('subscribes to the imports, maps messages back to their original subject and unsubscribes when the browser disconnects', async () => {
		const sub = fakeSource([{ subject: 'from.alpha.kubemoot.chat.alpha.scout', data: encoder.encode('hello') }]);
		const subscribe = vi.fn(() => sub);
		getNatsConnection.mockResolvedValue({ subscribe });

		const reader = await open(subscribeGET as unknown as Handler, '/nats/subscribe?subject=kubemoot.chat.>');

		expect(await readEvent(reader)).toEqual({ type: 'connected', subject: 'kubemoot.chat.>' });
		expect(await readEvent(reader)).toMatchObject({ type: 'message', subject: 'kubemoot.chat.alpha.scout', data: 'hello' });
		expect(subscribe).toHaveBeenCalledTimes(1);
		expect(subscribe).toHaveBeenCalledWith('from.*.kubemoot.chat.>');

		await reader.cancel('browser closed the tab');

		expect(sub.unsubscribe).toHaveBeenCalledTimes(1);
	});

	it('subscribes to the three imported families by default and releases each', async () => {
		const subs = [fakeSource([]), fakeSource([]), fakeSource([])];
		const subscribe = vi.fn().mockReturnValueOnce(subs[0]).mockReturnValueOnce(subs[1]).mockReturnValueOnce(subs[2]);
		getNatsConnection.mockResolvedValue({ subscribe });

		const reader = await open(subscribeGET as unknown as Handler, '/nats/subscribe');
		expect(await readEvent(reader)).toEqual({ type: 'connected', subject: 'kubemoot.>' });
		expect(subscribe.mock.calls.map((c) => c[0])).toEqual([
			'from.*.kubemoot.discuss.>',
			'from.*.kubemoot.lifecycle.>',
			'from.*.kubemoot.chat.>'
		]);
		await reader.cancel();
		subs.forEach((sub) => expect(sub.unsubscribe).toHaveBeenCalledTimes(1));
	});

	it('drops a message a JetStream consumer aimed at the subscription, and one that is not an import', async () => {
		const sub = fakeSource([
			{ subject: 'from.alpha.kubemoot.chat.alpha.a', data: encoder.encode('replayed'), reply: '$JS.ACK.S.C.1.1.1.1.0' },
			{ subject: 'kubemoot.chat.alpha.b', data: encoder.encode('not from the feed') },
			{ subject: 'from.alpha.kubemoot.chat.alpha.c', data: encoder.encode('live') }
		]);
		getNatsConnection.mockResolvedValue({ subscribe: () => sub });
		const reader = await open(subscribeGET as unknown as Handler, '/nats/subscribe?subject=kubemoot.chat.>');
		await readEvent(reader);
		expect(await readEvent(reader)).toMatchObject({ subject: 'kubemoot.chat.alpha.c', data: 'live' });
		await reader.cancel();
	});

	it.each(['from.>', '>', 'kubemoot.streams.>', '$JS.API.>', 'kubemoot.discuss'])('refuses the filter %s, which is not feed, and opens no subscription', async (subject) => {
		const subscribe = vi.fn();
		getNatsConnection.mockResolvedValue({ subscribe });
		const res = await (subscribeGET as unknown as Handler)({ url: new URL(`http://dashboard/api/nats/subscribe?subject=${encodeURIComponent(subject)}`) });
		expect(res.status).toBe(403);
		expect(subscribe).not.toHaveBeenCalled();
	});

	it('sends an error event when NATS is unreachable', async () => {
		getNatsConnection.mockRejectedValue(new Error('connection refused'));
		const reader = await open(subscribeGET as unknown as Handler, '/nats/subscribe');
		expect(await readEvent(reader)).toEqual({
			type: 'error',
			error: 'connection refused'
		});
	});
});
