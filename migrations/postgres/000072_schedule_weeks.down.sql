-- Reverse of 000072_schedule_weeks.up.sql. Schedules that leave weeks out run
-- every week again.

ALTER TABLE "schedules" DROP COLUMN "weeks";
