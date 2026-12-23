import { afterEach, describe, expect, it } from 'vitest';

import { dateLocale } from '#lib/i18n/date-locale.js';
import { setLocale } from '#lib/i18n/locale.svelte.js';
import { formatTimestamp } from '#lib/workflow-editor/execution.js';

import { exactly, when, whenInline } from './when';

afterEach(() => setLocale('en'));

// Built from local parts, so the test reads the same in every time zone.
const at = (year: number, month: number, day: number, hour: number, minute: number, second = 0) => new Date(year, month - 1, day, hour, minute, second);
const now = at(2026, 12, 23, 20, 0);
// Some ICU versions separate the time from AM/PM with a narrow no-break space.
const plain = (text: string | undefined) => text?.replace(/\s/g, ' ');

describe('when', () => {
	it('leaves out what a reader of a list does not need', () => {
		expect(plain(when(at(2026, 12, 23, 8, 46, 19).toISOString(), now, 'en-US'))).toBe('Today, 8:46 AM');
		expect(plain(when(at(2026, 12, 21, 19, 54, 12).toISOString(), now, 'en-US'))).toBe('Dec 21, 7:54 PM');
		expect(plain(when(at(2025, 12, 21, 19, 54).toISOString(), now, 'en-US'))).toBe('Dec 21, 2025, 7:54 PM');
	});

	it('is written in the language of the app', () => {
		setLocale('id');
		expect(when(at(2026, 12, 23, 8, 46).toISOString(), now, 'id')).toBe('Hari ini, 08.46');
		expect(when(at(2026, 5, 21, 8, 46).toISOString(), now, 'id')).toMatch(/^21 Mei/);
	});

	it('starts small inside a sentence, but a month keeps its capital', () => {
		expect(plain(whenInline(at(2026, 12, 23, 8, 46).toISOString(), now, 'en-US'))).toBe('today, 8:46 AM');
		expect(plain(whenInline(at(2026, 12, 21, 8, 46).toISOString(), now, 'en-US'))).toBe('Dec 21, 8:46 AM');
		expect(whenInline(undefined, now, 'en-US')).toBe('—');
	});

	it('has no time for a missing, broken or zero one', () => {
		for (const value of [undefined, null, '', 'nonsense', '0001-01-01T00:00:00Z']) {
			expect(when(value, now, 'en-US')).toBe('—');
			expect(exactly(value, 'en-US')).toBeUndefined();
		}
	});

	it('keeps the exact time for the title', () => {
		expect(plain(exactly(at(2026, 12, 23, 8, 46, 19).toISOString(), 'en-US'))).toMatch(/^Dec 23, 2026, (?:at )?8:46:19 AM/);
	});
});

describe('dateLocale', () => {
	it('takes the browser region only for the language the app speaks', () => {
		expect(dateLocale('en', ['id-ID', 'en-GB', 'en-US'])).toBe('en-GB');
		expect(dateLocale('id', ['en-US'])).toBe('id');
		expect(dateLocale('id', ['id-ID', 'en-US'])).toBe('id-ID');
	});

	it('is what a timestamp without a locale is written in', () => {
		setLocale('id');
		expect(formatTimestamp(at(2026, 5, 21, 8, 46).toISOString())).toContain('Mei');
	});
});
