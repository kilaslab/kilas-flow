-- A partial index over queued runs only, keyed the way fair claiming reads
-- them: by tenant, then oldest first.
--
-- Fair claiming (FEAT-rdfjh1) picks the least loaded tenant with queued work
-- and then that tenant's oldest queued run. Before this index the pick grouped
-- every queued row by tenant, so each claim's cost grew with the backlog: the
-- load test (e2e/loadtest) measured 11.9 ms a claim at 2,600 queued rows, 60%
-- of the database's time, and throughput fell as the queue grew. With this
-- index the pick walks one entry per tenant with queued work, and the tenant's
-- oldest run is the first entry under its key.
--
-- Partial on purpose: queued rows are a small, short-lived slice of a table
-- that only grows, so the index stays the size of the backlog rather than the
-- history, and a finished run costs it nothing. The predicate is spelled the
-- way the claim queries spell it, a literal, so the planner can match it.

CREATE INDEX IF NOT EXISTS `idx_executions_queued_tenant` ON `executions` (`tenant_id`,`started_at`,`id`) WHERE `status` = 'queued';
