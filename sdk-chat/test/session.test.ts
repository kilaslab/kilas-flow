// @vitest-environment jsdom

import { afterEach, describe, expect, it, vi } from 'vitest';

import { createSessionId, SessionStore, sessionKey } from '../src/session.js';

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

afterEach(() => {
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
	localStorage.clear();
	sessionStorage.clear();
});

describe('sessionKey', () => {
	it('resolves a path against the page, so a path and its absolute URL share a key', () => {
		expect(sessionKey('/webhook/a')).toBe(sessionKey(`${location.origin}/webhook/a`));
		expect(sessionKey('/webhook/a')).not.toBe(sessionKey('/webhook/b'));
	});
});

describe('createSessionId', () => {
	it('uses randomUUID where it exists', () => {
		expect(createSessionId()).toMatch(UUID);
	});

	it('builds a version-4 UUID from getRandomValues outside a secure context', () => {
		const getRandomValues = vi.fn((bytes: Uint8Array) => bytes.fill(0xff));
		vi.stubGlobal('crypto', { getRandomValues });
		const id = createSessionId();
		expect(getRandomValues).toHaveBeenCalledOnce();
		expect(id).toBe('ffffffff-ffff-4fff-bfff-ffffffffffff');
		expect(id).toMatch(UUID);
	});
});

describe('SessionStore', () => {
	it('keeps one id per webhook URL in localStorage', () => {
		const first = new SessionStore('/webhook/a', 'local', true);
		expect(first.stored()).toBeNull();
		const id = first.current();
		expect(id).toMatch(UUID);
		expect(new SessionStore('/webhook/a', 'local', true).stored()).toBe(id);
		expect(new SessionStore('/webhook/b', 'local', true).stored()).toBeNull();
		expect(localStorage.getItem(sessionKey('/webhook/a'))).toBe(id);
	});

	it('rotates to a new id', () => {
		const store = new SessionStore('/webhook/rotate', 'session', true);
		const before = store.current();
		const after = store.rotate();
		expect(after).not.toBe(before);
		expect(store.current()).toBe(after);
		expect(sessionStorage.getItem(sessionKey('/webhook/rotate'))).toBe(after);
	});

	it('keeps nothing in the browser unless asked to persist', () => {
		const store = new SessionStore('/webhook/default', 'local');
		const id = store.current();
		expect(store.current()).toBe(id);
		expect(localStorage.length + sessionStorage.length).toBe(0);
		expect(new SessionStore('/webhook/default', 'local').stored()).toBeNull();
		expect(new SessionStore('/webhook/default', 'local', true).stored()).toBeNull();
	});

	it('keeps a memory session out of browser storage', () => {
		const store = new SessionStore('/webhook/memory', 'memory', true);
		const id = store.current();
		expect(localStorage.length + sessionStorage.length).toBe(0);
		expect(new SessionStore('/webhook/memory', 'memory', true).stored()).toBe(id);
	});

	it('falls back to memory when the storage cannot even be opened', () => {
		vi.spyOn(window, 'localStorage', 'get').mockImplementation(() => {
			throw new DOMException('The operation is insecure.', 'SecurityError');
		});
		const store = new SessionStore('/webhook/sandboxed', 'local', true);
		const id = store.current();
		expect(id).toMatch(UUID);
		expect(store.current()).toBe(id);
		expect(new SessionStore('/webhook/sandboxed', 'local', true).stored()).toBe(id);
	});

	it('falls back to memory when a write throws, and keeps the same id afterwards', () => {
		vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
			throw new DOMException('Quota exceeded', 'QuotaExceededError');
		});
		const store = new SessionStore('/webhook/full', 'local', true);
		const id = store.current();
		expect(store.current()).toBe(id);
		expect(store.stored()).toBe(id);
	});
});
