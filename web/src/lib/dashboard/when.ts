import { dateLocale } from '#lib/i18n/date-locale.js';
import * as m from '#lib/paraglide/messages.js';

/**
 * A time in a list: "Today, 8:46 AM", "Dec 21, 8:46 AM", and the year only
 * when it is another one. A list is scanned, so seconds and what every row
 * repeats stay out; the cell's title carries the exact time (`exactly`).
 */
export function when(value: string | undefined | null, now: Date = new Date(), locale: string = dateLocale()): string {
	const date = instant(value);
	if (!date) return m.executions_timestamp_unknown();
	if (sameDay(date, now)) return m.common_today_at({ time: date.toLocaleTimeString(locale, clock(locale)) });
	return date.toLocaleString(locale, {
		month: 'short',
		day: 'numeric',
		...(date.getFullYear() === now.getFullYear() ? {} : { year: 'numeric' }),
		...clock(locale)
	});
}

/** A time in a sentence that names it as one: "at 8:46 AM", "at Dec 21, 8:46 AM". */
export function clockTime(value: string, now: Date = new Date(), locale: string = dateLocale()): string {
	const date = new Date(value);
	return sameDay(date, now) ? date.toLocaleTimeString(locale, clock(locale)) : when(value, now, locale);
}

/** "8:46 AM", but "08:46" and "08.46" where a day has 24 hours. */
function clock(locale: string): Intl.DateTimeFormatOptions {
	const { hour12 } = new Intl.DateTimeFormat(locale, { hour: 'numeric' }).resolvedOptions();
	return { hour: hour12 ? 'numeric' : '2-digit', minute: '2-digit' };
}

/** `when` inside a sentence: "created today, 8:46 AM". */
export function whenInline(value: string | undefined | null, now: Date = new Date(), locale: string = dateLocale()): string {
	const text = when(value, now, locale);
	const date = instant(value);
	return date && sameDay(date, now) ? text.charAt(0).toLocaleLowerCase(locale) + text.slice(1) : text;
}

/** The same instant to the second, with its year and zone, for a title. */
export function exactly(value: string | undefined | null, locale: string = dateLocale()): string | undefined {
	return instant(value)?.toLocaleString(locale, { dateStyle: 'medium', timeStyle: 'long' });
}

function instant(value: string | undefined | null): Date | null {
	if (!value) return null;
	const date = new Date(value);
	// Year 1 is the scheduler's "never", not a time.
	return Number.isNaN(date.getTime()) || date.getUTCFullYear() <= 1 ? null : date;
}

function sameDay(left: Date, right: Date): boolean {
	return left.getFullYear() === right.getFullYear() && left.getMonth() === right.getMonth() && left.getDate() === right.getDate();
}
