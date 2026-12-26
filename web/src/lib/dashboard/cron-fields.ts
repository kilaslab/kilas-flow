import { dateLocale } from '#lib/i18n/date-locale.js';

/**
 * How many cron fields an expression has once its zone prefix is set aside.
 *
 * The server's parser (internal/scheduler) takes five fields, or six with
 * seconds first, after an optional `TZ=Area/City ` or `CRON_TZ=` prefix, and
 * this counts them the way its FieldCount does. The schedule form uses it to
 * refuse the one mistake a person makes most — a sentence, or a field too few —
 * before the request, in their language. Everything else about an expression
 * (a range past its maximum, an unknown zone) is left to the parser, which is
 * the only thing that knows.
 */
export function cronFieldCount(expression: string): number {
	let rest = expression.trim();
	if (rest.startsWith('TZ=') || rest.startsWith('CRON_TZ=')) {
		const space = rest.search(/\s/);
		rest = space < 0 ? '' : rest.slice(space).trim();
	}
	return rest === '' ? 0 : rest.split(/\s+/).length;
}

/** The zone a schedule is read in when its expression names none. */
export const DEFAULT_CRON_ZONE = 'UTC';

/**
 * Splits an expression into the zone its `TZ=Area/City ` (or `CRON_TZ=`)
 * prefix names and the fields after it. The schedule form keeps the two in
 * separate controls and joins them again with {@link joinCronZone}; neither
 * function reads the fields, which stay the server parser's to judge.
 */
export function splitCronZone(expression: string): { zone: string; fields: string } {
	const trimmed = expression.trim();
	const prefix = ['TZ=', 'CRON_TZ='].find((candidate) => trimmed.startsWith(candidate));
	if (!prefix) return { zone: DEFAULT_CRON_ZONE, fields: trimmed };
	const space = trimmed.search(/\s/);
	if (space < 0) return { zone: trimmed.slice(prefix.length) || DEFAULT_CRON_ZONE, fields: '' };
	return { zone: trimmed.slice(prefix.length, space) || DEFAULT_CRON_ZONE, fields: trimmed.slice(space).trim() };
}

/** The expression a schedule stores: the fields, behind a `TZ=` prefix unless the zone is UTC. */
export function joinCronZone(zone: string, fields: string): string {
	const trimmed = fields.trim();
	return !zone || zone === DEFAULT_CRON_ZONE ? trimmed : `TZ=${zone} ${trimmed}`;
}

/**
 * An instant as a clock in `zone` reads it, ending in the zone's own short
 * name ("Mon, Sep 7, 09:00 AM GMT+7"), so a run time is never shown without
 * saying whose time it is. Without a zone it is the browser's. Seconds appear
 * only when the instant has them, and the year only when it is another one. A
 * zone this browser does not know falls back to UTC, which the label then
 * says.
 */
export function formatRunTime(value: string, zone?: string, locale?: string): string {
	const date = new Date(value);
	if (Number.isNaN(date.getTime())) return value;
	const options: Intl.DateTimeFormatOptions = {
		weekday: 'short',
		year: date.getFullYear() === new Date().getFullYear() ? undefined : 'numeric',
		month: 'short',
		day: 'numeric',
		hour: '2-digit',
		minute: '2-digit',
		second: date.getUTCSeconds() === 0 ? undefined : '2-digit',
		timeZoneName: 'short'
	};
	try {
		return new Intl.DateTimeFormat(locale ?? dateLocale(), { ...options, timeZone: zone }).format(date);
	} catch {
		return new Intl.DateTimeFormat(locale ?? dateLocale(), { ...options, timeZone: 'UTC' }).format(date);
	}
}
