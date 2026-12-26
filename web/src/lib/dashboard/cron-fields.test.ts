import { describe, expect, it } from 'vitest';

import { cronFieldCount, formatRunTime, joinCronZone, splitCronZone } from './cron-fields';

// Standalone: cron-fields.ts had no test file. The closest, form-errors.test.ts,
// covers where a refusal is shown, not how an expression is taken apart.
describe('the schedule form reading of a cron expression', () => {
	it('counts fields after the zone prefix, as the server does', () => {
		expect(cronFieldCount('0 9 * * 1-5')).toBe(5);
		expect(cronFieldCount('TZ=Asia/Jakarta 0 9 * *')).toBe(4);
		expect(cronFieldCount('  ')).toBe(0);
	});

	it('splits the zone prefix from the fields and joins them back unchanged', () => {
		expect(splitCronZone('TZ=Asia/Jakarta 0 9 * * 1-5')).toEqual({ zone: 'Asia/Jakarta', fields: '0 9 * * 1-5' });
		expect(splitCronZone('CRON_TZ=Europe/Paris  */5 * * * *')).toEqual({ zone: 'Europe/Paris', fields: '*/5 * * * *' });
		expect(splitCronZone('0 9 * * *')).toEqual({ zone: 'UTC', fields: '0 9 * * *' });
		expect(splitCronZone('TZ=Asia/Jakarta')).toEqual({ zone: 'Asia/Jakarta', fields: '' });

		for (const expression of ['TZ=Asia/Jakarta 0 9 * * 1-5', '0 9 * * *', '*/30 * * * * *']) {
			const { zone, fields } = splitCronZone(expression);
			expect(joinCronZone(zone, fields)).toBe(expression);
		}
	});

	it('writes no prefix for UTC, the zone an expression is read in without one', () => {
		expect(joinCronZone('UTC', ' 0 9 * * * ')).toBe('0 9 * * *');
		expect(joinCronZone('', '0 9 * * *')).toBe('0 9 * * *');
		expect(joinCronZone('Asia/Jakarta', '0 9 * * *')).toBe('TZ=Asia/Jakarta 0 9 * * *');
	});

	it('labels a run time with the zone it is shown in', () => {
		// 02:00 UTC is nine in the morning in Jakarta, all year.
		const jakarta = formatRunTime('2026-09-07T02:00:00Z', 'Asia/Jakarta', 'en-US');
		expect(jakarta).toContain('09:00');
		expect(jakarta).toMatch(/GMT\+7$/);
		expect(jakarta).not.toMatch(/:00:00/);

		expect(formatRunTime('2026-09-07T02:00:30Z', 'UTC', 'en-US')).toMatch(/02:00:30.*UTC$/);
		// A zone this runtime cannot load is shown in UTC, and says so.
		expect(formatRunTime('2026-09-07T02:00:00Z', 'Mars/Olympus', 'en-US')).toMatch(/02:00.*UTC$/);
		expect(formatRunTime('not a date', 'UTC', 'en-US')).toBe('not a date');
		// A run each 29 February is years away.
		const year = new Date().getFullYear();
		expect(formatRunTime(`${year}-06-01T02:00:00Z`, 'UTC', 'en-US')).not.toContain(String(year));
		expect(formatRunTime(`${year + 2}-06-01T02:00:00Z`, 'UTC', 'en-US')).toContain(String(year + 2));
	});
});
