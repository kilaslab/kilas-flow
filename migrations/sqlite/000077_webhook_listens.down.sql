-- Reverse of 000077_webhook_listens.up.sql. A window that is open closes: the
-- sender is told that no active workflow answers.
--
-- The indexes go with their table, so only the table is named.

DROP TABLE `webhook_listens`;
