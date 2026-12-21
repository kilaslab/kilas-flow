import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { COPY_FEEDBACK_MS, CopyFeedback } from './copy-feedback.svelte';

// Standalone: the other copy buttons call copyToClipboard (clipboard.ts) and
// keep no state of their own; this one is shared by the chat's session chip
// and every reply's Copy button, which each show a tick, so it is a module.

describe('CopyFeedback', () => {
	beforeEach(() => vi.useFakeTimers());
	afterEach(() => vi.useRealTimers());

	it('copies the text and ticks the one control that copied it, for a moment', async () => {
		const written: string[] = [];
		const copy = new CopyFeedback(async (text) => {
			written.push(text);
			return true;
		});

		expect(await copy.copy('session', 'a1b2c3d4-0000')).toBe(true);
		expect(written).toEqual(['a1b2c3d4-0000']);
		expect(copy.copied('session')).toBe(true);
		expect(copy.copied('message-1')).toBe(false);

		vi.advanceTimersByTime(COPY_FEEDBACK_MS);
		expect(copy.copied('session')).toBe(false);
	});

	it('shows no tick for a copy the writer says failed, and drops the tick another control had', async () => {
		const copy = new CopyFeedback(async (text) => text !== 'refused');
		await copy.copy('message-1', 'fine');
		expect(copy.copied('message-1')).toBe(true);

		expect(await copy.copy('message-2', 'refused')).toBe(false);
		expect(copy.copied('message-2')).toBe(false);
		expect(copy.copied('message-1')).toBe(false);
	});

	it('treats a writer that throws as a failed copy', async () => {
		const copy = new CopyFeedback(async () => {
			throw new DOMException('denied', 'NotAllowedError');
		});
		expect(await copy.copy('session', 'id')).toBe(false);
		expect(copy.copied('session')).toBe(false);
	});

	it('moves the tick to the control used last and restarts its timer', async () => {
		const copy = new CopyFeedback(async () => true);
		await copy.copy('message-1', 'one');
		vi.advanceTimersByTime(COPY_FEEDBACK_MS - 100);
		await copy.copy('message-2', 'two');
		expect(copy.copied('message-1')).toBe(false);
		vi.advanceTimersByTime(200);
		expect(copy.copied('message-2')).toBe(true);
		copy.clear();
		expect(copy.copied('message-2')).toBe(false);
	});

	it('gives a copy that lands while another is in flight its whole moment', async () => {
		const pending: ((copied: boolean) => void)[] = [];
		const copy = new CopyFeedback(() => new Promise<boolean>((resolve) => pending.push(resolve)));
		const first = copy.copy('message-1', 'one');
		const second = copy.copy('message-2', 'two');

		pending[0](true);
		await first;
		vi.advanceTimersByTime(500);
		pending[1](true);
		await second;
		expect(copy.copied('message-2')).toBe(true);

		// The first copy's moment ends here; the second's does not.
		vi.advanceTimersByTime(COPY_FEEDBACK_MS - 500);
		expect(copy.copied('message-2')).toBe(true);
		vi.advanceTimersByTime(500);
		expect(copy.copied('message-2')).toBe(false);
	});
});
