import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { REANNOUNCE_MS, unauthorizedNotice } from './unauthorized-notice';

describe('unauthorizedNotice', () => {
	beforeEach(() => void vi.useFakeTimers());
	afterEach(() => void vi.useRealTimers());

	it('announces the refusals of one moment once, and what is refused after that when the wait is over', () => {
		const announce = vi.fn();
		const notice = unauthorizedNotice(announce);
		notice.refused();
		notice.refused();
		notice.refused();
		expect(announce).toHaveBeenCalledTimes(1);
		vi.advanceTimersByTime(REANNOUNCE_MS - 1);
		expect(announce).toHaveBeenCalledTimes(1);
		vi.advanceTimersByTime(1);
		expect(announce).toHaveBeenCalledTimes(2);
		vi.advanceTimersByTime(10 * REANNOUNCE_MS);
		expect(announce).toHaveBeenCalledTimes(2);
		notice.refused();
		expect(announce).toHaveBeenCalledTimes(3);
	});

	it('says nothing more once a new session came', () => {
		const announce = vi.fn();
		const notice = unauthorizedNotice(announce);
		notice.refused();
		notice.refused();
		notice.settled();
		vi.advanceTimersByTime(10 * REANNOUNCE_MS);
		expect(announce).toHaveBeenCalledTimes(1);
	});

	it('does not ask without end when each new session is refused as well', () => {
		// The host answers in 50 ms, and the frame reads again.
		const announce = vi.fn(() => {
			setTimeout(() => {
				notice.settled();
				notice.refused();
			}, 50);
		});
		const notice = unauthorizedNotice(announce);
		notice.refused();
		vi.advanceTimersByTime(6 * REANNOUNCE_MS - 1);
		expect(announce).toHaveBeenCalledTimes(6);
	});

	it('goes on when the clock was set back', () => {
		const announce = vi.fn();
		const notice = unauthorizedNotice(announce);
		notice.refused();
		vi.setSystemTime(Date.now() - 3_600_000);
		notice.refused();
		expect(announce).toHaveBeenCalledTimes(2);
	});
});
