import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { COPY_FEEDBACK_MS, CopyFeedback } from './copy-feedback.svelte';

// Standalone: the other copy buttons (webhook-address.svelte, the activation
// notices) keep their feedback inline in the component; this one is shared by
// the chat's session chip and every message's Copy, so it is a module.

describe('CopyFeedback', () => {
	beforeEach(() => vi.useFakeTimers());
	afterEach(() => vi.useRealTimers());

	it('copies the text and says so on the one control that copied it, for a moment', async () => {
		const written: string[] = [];
		const copy = new CopyFeedback(async (text) => void written.push(text));

		expect(await copy.copy('session', 'a1b2c3d4-0000')).toBe(true);
		expect(written).toEqual(['a1b2c3d4-0000']);
		expect(copy.for('session')).toBe('copied');
		expect(copy.for('message-1')).toBeNull();

		vi.advanceTimersByTime(COPY_FEEDBACK_MS);
		expect(copy.for('session')).toBeNull();
	});

	it('names a copy the browser refused instead of claiming it worked', async () => {
		const copy = new CopyFeedback(async () => {
			throw new DOMException('denied', 'NotAllowedError');
		});
		expect(await copy.copy('message-1', 'hello')).toBe(false);
		expect(copy.for('message-1')).toBe('failed');
	});

	it('treats a page with no clipboard API at all as a failure', async () => {
		vi.stubGlobal('navigator', {});
		try {
			const copy = new CopyFeedback();
			expect(await copy.copy('session', 'id')).toBe(false);
			expect(copy.for('session')).toBe('failed');
		} finally {
			vi.unstubAllGlobals();
		}
	});

	it('moves the feedback to the control used last and restarts its timer', async () => {
		const copy = new CopyFeedback(async () => {});
		await copy.copy('message-1', 'one');
		vi.advanceTimersByTime(COPY_FEEDBACK_MS - 100);
		await copy.copy('message-2', 'two');
		expect(copy.for('message-1')).toBeNull();
		vi.advanceTimersByTime(200);
		expect(copy.for('message-2')).toBe('copied');
		copy.clear();
		expect(copy.for('message-2')).toBeNull();
	});
});
