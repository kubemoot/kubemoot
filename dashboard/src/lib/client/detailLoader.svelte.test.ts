import { afterEach, describe, expect, it, vi } from 'vitest';
import { assignIfChanged, DetailLoader } from './detailLoader.svelte.js';

afterEach(() => vi.unstubAllGlobals());

const answer = (body: unknown, status = 200) => vi.fn(async () => new Response(JSON.stringify(body), { status }));

describe('DetailLoader', () => {
	it('loads the resource and stops loading', async () => {
		vi.stubGlobal('fetch', answer({ metadata: { name: 'x' } }));
		const d = new DetailLoader<{ metadata: { name: string } }>('skill');
		expect(d.loading).toBe(true);
		await d.load('/api/x');
		expect(d.resource?.metadata.name).toBe('x');
		expect(d.loading).toBe(false);
		expect(d.error).toBeNull();
	});

	it('says what the server said when the first load fails', async () => {
		vi.stubGlobal('fetch', answer({ error: 'You do not have permission' }, 403));
		const d = new DetailLoader('skill');
		await d.load('/api/x');
		expect(d.error).toBe('You do not have permission');
		expect(d.resource).toBeNull();
	});

	it('says the kind was not found when the answer has no reason', async () => {
		vi.stubGlobal('fetch', answer({}, 404));
		const d = new DetailLoader('skill');
		await d.load('/api/x');
		expect(d.error).toBe('The skill was not found');
	});

	it('keeps what is on screen when a refresh fails, and shows no loading mark for it', async () => {
		vi.stubGlobal('fetch', answer({ metadata: { name: 'x' } }));
		const d = new DetailLoader<{ metadata: { name: string } }>('skill');
		await d.load('/api/x');
		vi.stubGlobal('fetch', vi.fn(async () => Promise.reject(new Error('network'))));
		const refresh = d.load('/api/x');
		expect(d.loading).toBe(false);
		await refresh;
		expect(d.error).toBeNull();
		expect(d.resource?.metadata.name).toBe('x');
	});

	it('reports a network failure on the first load', async () => {
		vi.stubGlobal('fetch', vi.fn(async () => Promise.reject(new Error('network down'))));
		const d = new DetailLoader('skill');
		await d.load('/api/x');
		expect(d.error).toBe('network down');
	});
});

const versioned = (resourceVersion: string, name = 'x') => ({ metadata: { name, resourceVersion } });

describe('DetailLoader refreshes', () => {
	it('never sets the loading state on a refresh once the object has loaded', async () => {
		vi.stubGlobal('fetch', answer(versioned('1')));
		const d = new DetailLoader<ReturnType<typeof versioned>>('skill');
		await d.load('/api/x');
		const seen: boolean[] = [];
		const refresh = d.load('/api/x');
		seen.push(d.loading);
		await refresh;
		seen.push(d.loading);
		expect(seen).toEqual([false, false]);
	});

	it('assigns nothing when the resourceVersion is unchanged, and the new object when it changed', async () => {
		vi.stubGlobal('fetch', answer(versioned('1')));
		const d = new DetailLoader<ReturnType<typeof versioned>>('skill');
		await d.load('/api/x');
		const held = d.resource;
		await d.load('/api/x');
		expect(d.resource).toBe(held);
		vi.stubGlobal('fetch', answer(versioned('2')));
		await d.load('/api/x');
		expect(d.resource).not.toBe(held);
		expect(d.resource?.metadata.resourceVersion).toBe('2');
	});

	it('polls through refresh only while no watch is open', async () => {
		const fetchMock = answer(versioned('1'));
		vi.stubGlobal('fetch', fetchMock);
		const d = new DetailLoader<ReturnType<typeof versioned>>('skill');
		await d.refresh('/api/x');
		expect(fetchMock).toHaveBeenCalledTimes(1);
		d.watching = true;
		await d.refresh('/api/x');
		expect(fetchMock).toHaveBeenCalledTimes(1);
	});
});

class FakeSource {
	static readonly instances: FakeSource[] = [];
	static get last(): FakeSource {
		return FakeSource.instances[FakeSource.instances.length - 1];
	}
	onmessage: ((e: { data: string }) => void) | null = null;
	listeners: Record<string, (() => void)[]> = {};
	closed = false;
	constructor(public url: string) {
		FakeSource.instances.push(this);
	}
	addEventListener(type: string, fn: () => void) {
		const held = this.listeners[type] ?? [];
		held.push(fn);
		this.listeners[type] = held;
	}
	fire(type: string) {
		for (const fn of this.listeners[type] ?? []) fn();
	}
	send(type: string, object: unknown) {
		this.onmessage?.({ data: JSON.stringify({ kind: 'Skill', type, object }) });
	}
	close() {
		this.closed = true;
	}
}

describe('DetailLoader follow', () => {
	it('folds the watch events for its object in place and ignores others', () => {
		vi.stubGlobal('EventSource', FakeSource);
		const d = new DetailLoader<ReturnType<typeof versioned>>('skill');
		const stop = d.follow('skills', 'x', 'ns');
		FakeSource.last.fire('open');
		expect(d.watching).toBe(true);
		FakeSource.last.send('MODIFIED', versioned('5', 'other'));
		expect(d.resource).toBeNull();
		FakeSource.last.send('MODIFIED', versioned('5'));
		expect(d.resource?.metadata.resourceVersion).toBe('5');
		const held = d.resource;
		FakeSource.last.send('MODIFIED', versioned('5'));
		expect(d.resource).toBe(held);
		FakeSource.last.fire('error');
		expect(d.watching).toBe(false);
		stop();
		expect(FakeSource.last.closed).toBe(true);
	});

	it('says the object was deleted', () => {
		vi.stubGlobal('EventSource', FakeSource);
		const d = new DetailLoader<ReturnType<typeof versioned>>('skill');
		d.follow('skills', 'x', 'ns');
		FakeSource.last.send('DELETED', versioned('6'));
		expect(d.error).toBe('The skill was deleted');
	});

	it('stays unwatched without EventSource', () => {
		vi.stubGlobal('EventSource', undefined);
		const d = new DetailLoader('skill');
		d.follow('skills', 'x', 'ns')();
		expect(d.watching).toBe(false);
	});
});

describe('assignIfChanged and the kind of an event', () => {
	it('keeps the held value when the new one is equal by value, a Map included', () => {
		const held = { a: [1] };
		expect(assignIfChanged(held, { a: [1] })).toBe(held);
		const next = { a: [2] };
		expect(assignIfChanged(held, next)).toBe(next);
		const map = new Map([['k', [1]]]);
		expect(assignIfChanged(map, new Map([['k', [1]]]))).toBe(map);
	});

	it('ignores an event of another kind that carries the same name', () => {
		vi.stubGlobal('EventSource', FakeSource);
		const d = new DetailLoader<ReturnType<typeof versioned>>('skill');
		d.follow('skills', 'x', 'ns');
		FakeSource.last.onmessage?.({ data: JSON.stringify({ kind: 'Model', type: 'MODIFIED', object: versioned('9') }) });
		expect(d.resource).toBeNull();
	});
});
