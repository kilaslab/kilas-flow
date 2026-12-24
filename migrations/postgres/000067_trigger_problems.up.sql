-- How a trigger that polls or holds a subscription open is doing, for the editor
-- to show. Until now only the server's log knew.
--
-- problem is a short code of internal/triggerproblem, empty while there is none:
-- never an error's text, which can name hosts and hold what a service wrote.
-- problem_since is when that problem began, and connected_at when the
-- subscription of a consuming trigger was opened; it holds only while the row's
-- lease does. Every existing row starts without a problem, and gets its state
-- with its next poll or subscription.
--
-- retry_soon says a credential was changed while the poll ran with the old one: if
-- that poll fails, the next one is due at once.

ALTER TABLE "poll_cursors" ADD COLUMN "problem" varchar(32) NOT NULL DEFAULT '';
ALTER TABLE "poll_cursors" ADD COLUMN "problem_since" timestamptz;
ALTER TABLE "poll_cursors" ADD COLUMN "connected_at" timestamptz;
ALTER TABLE "poll_cursors" ADD COLUMN "retry_soon" boolean NOT NULL DEFAULT false;
