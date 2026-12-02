-- Reverse of execution_plans.up.sql. A queued partial run then runs its whole
-- graph, and a queued draft run runs the revision recorded beside it.

DROP TABLE IF EXISTS "execution_plans";
