-- How many weeks lie between the weeks a schedule runs in. A cron expression
-- can't leave weeks out, so "every 2 weeks" ran every week.
--
-- 0 is a row whose rule has not been looked at: every row there is now. The
-- scheduler reads the rule from the workflow once, when the row comes due, and
-- writes the number here. 1 is every week.

ALTER TABLE `schedules` ADD COLUMN `weeks` integer NOT NULL DEFAULT 0;
