import { describe, expect, it, vi } from 'vitest';

import { REANNOUNCE_MS, unauthorizedNotice } from './unauthorized-notice';

describe('unauthorizedNotice', () => {
	it('announces the refusals of one moment once, and a later one again', () => {
		let now = 1_000;
		const announce = vi.fn();
		const notice = unauthorizedNotice(announce, () => now);
		notice.refused();
		notice.refused();
		now += REANNOUNCE_MS - 1;
		notice.refused();
		expect(announce).toHaveBeenCalledTimes(1);
		now += 1;
		notice.refused();
		expect(announce).toHaveBeenCalledTimes(2);
	});

	it('announces the first refusal of a new session at once', () => {
		const announce = vi.fn();
		const notice = unauthorizedNotice(announce, () => 1_000);
		notice.refused();
		notice.renewed();
		notice.refused();
		expect(announce).toHaveBeenCalledTimes(2);
	});
});
