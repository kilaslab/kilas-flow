import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { isModuleLoadFailure, serverAnswers, whenServerIsBack } from './page-error';

describe('a navigation that failed', () => {
	it.each([
		'Failed to fetch dynamically imported module: http://127.0.0.1/_app/immutable/nodes/9.js',
		'error loading dynamically imported module: http://127.0.0.1/_app/immutable/nodes/9.js',
		'Importing a module script failed.',
		'Unable to preload CSS for /_app/immutable/assets/9.css'
	])('is known as an unreachable server when the browser says "%s"', (text) => {
		expect(isModuleLoadFailure(new TypeError(text))).toBe(true);
	});

	it('is anything else when the page itself broke', () => {
		expect(isModuleLoadFailure(new TypeError("Cannot read properties of undefined (reading 'id')"))).toBe(false);
		expect(isModuleLoadFailure('Failed to fetch dynamically imported module')).toBe(false);
	});
});

describe('serverAnswers', () => {
	it('is true for a healthy answer and false for a proxy error or no answer', async () => {
		expect(await serverAnswers(async () => new Response('{}'))).toBe(true);
		expect(await serverAnswers(async () => new Response('', { status: 502 }))).toBe(false);
		expect(await serverAnswers(async () => Promise.reject(new TypeError('Failed to fetch')))).toBe(false);
	});
});

describe('whenServerIsBack', () => {
	beforeEach(() => void vi.useFakeTimers());
	afterEach(() => void vi.useRealTimers());

	it('keeps asking, and calls back once when the server answers', async () => {
		const answers = [false, false, true, true];
		const probe = vi.fn(async () => answers.shift() ?? true);
		const back = vi.fn();
		whenServerIsBack(back, { every: 100, probe });
		await vi.advanceTimersByTimeAsync(250);
		expect(probe).toHaveBeenCalledTimes(2);
		expect(back).not.toHaveBeenCalled();
		await vi.advanceTimersByTimeAsync(1000);
		expect(probe).toHaveBeenCalledTimes(3);
		expect(back).toHaveBeenCalledTimes(1);
	});

	it('stops when told to, even with a question in flight', async () => {
		const back = vi.fn();
		let answer: (value: boolean) => void = () => {};
		const stop = whenServerIsBack(back, { every: 100, probe: () => new Promise((resolve) => (answer = resolve)) });
		await vi.advanceTimersByTimeAsync(100);
		stop();
		answer(true);
		await vi.advanceTimersByTimeAsync(1000);
		expect(back).not.toHaveBeenCalled();
	});
});
