import { afterEach, describe, expect, it, vi } from 'vitest';
import { subscribeWatch } from './watch-registry.js';

class Source {
	static readonly made: Source[] = [];
	onmessage: ((e: { data: string }) => void) | null = null;
	closed = false;
	handlers = new Map<string, () => void>();
	constructor(public url: string) {
		Source.made.push(this);
	}
	addEventListener(type: string, fn: () => void) {
		this.handlers.set(type, fn);
	}
	close() {
		this.closed = true;
	}
}

afterEach(() => {
	vi.unstubAllGlobals();
	Source.made.length = 0;
});

describe('subscribeWatch', () => {
	it('opens one stream for two subscribers of one kind and closes it with the last unsubscribe', () => {
		vi.stubGlobal('EventSource', Source);
		const heard: string[] = [];
		const one = subscribeWatch('skills', 'ns', { message: (d) => heard.push(`one:${d}`) });
		const two = subscribeWatch('skills', 'ns', { message: (d) => heard.push(`two:${d}`) });
		expect(Source.made).toHaveLength(1);
		Source.made[0].onmessage?.({ data: 'x' });
		expect(heard).toEqual(['one:x', 'two:x']);
		one();
		expect(Source.made[0].closed).toBe(false);
		two();
		expect(Source.made[0].closed).toBe(true);
	});

	it('opens a separate stream for another kind or namespace, and a new one after all have left', () => {
		vi.stubGlobal('EventSource', Source);
		const a = subscribeWatch('skills', 'ns', { message: () => {} });
		const b = subscribeWatch('models', 'ns', { message: () => {} });
		const c = subscribeWatch('skills', 'other', { message: () => {} });
		expect(Source.made).toHaveLength(3);
		a();
		const d = subscribeWatch('skills', 'ns', { message: () => {} });
		expect(Source.made).toHaveLength(4);
		b();
		c();
		d();
	});

	it('tells a late subscriber that the stream is already open', () => {
		vi.stubGlobal('EventSource', Source);
		const first = subscribeWatch('skills', 'ns', { message: () => {} });
		Source.made[0].handlers.get('open')?.();
		const seen: boolean[] = [];
		subscribeWatch('skills', 'ns', { message: () => {}, status: (o) => seen.push(o) });
		expect(seen).toEqual([true]);
		first();
	});
});
