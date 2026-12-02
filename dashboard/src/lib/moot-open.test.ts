import { describe, expect, it } from 'vitest';
import { conversationQuery, mootQuery, requestedThread, withThread } from './moot-open.js';

describe('mootQuery', () => {
	it('carries the thread', () => {
		expect(mootQuery({ threadId: 't9' })).toBe('?thread=t9');
	});
});

describe('requestedThread', () => {
	it('reads the thread from the address', () => {
		expect(requestedThread(mootQuery({ threadId: 't9' }))).toEqual({ threadId: 't9' });
	});
	it('asks for nothing when the address names no thread', () => {
		expect(requestedThread('')).toBeNull();
		expect(requestedThread('?range=any')).toBeNull();
	});
});

describe('withThread', () => {
	it('writes the thread and keeps the filter', () => {
		expect(withThread('?status=failed&thread=old', { threadId: 't9' }).toString()).toBe('status=failed&thread=t9');
	});
	it('removes the thread when nothing is open', () => {
		expect(withThread('?q=gpu&thread=t9', null).toString()).toBe('q=gpu');
	});
});

describe('conversationQuery', () => {
	it('names the conversation and the thread', () => {
		const q = new URLSearchParams(conversationQuery({ conversationId: 'c-1', threadId: 't9' }));
		expect(q.get('conversation')).toBe('c-1');
		expect(requestedThread(`?${q}`)).toEqual({ threadId: 't9' });
	});
});
