-- Whether a key of a run's custom data came with the request that started the
-- run (an event or a tool call), rather than from an Execution Data node.
--
-- A retry starts with the first kind and not with the second: who a run is
-- about stays true, what its workflow found out on the way may not. Every row
-- there is so far came from a node.
ALTER TABLE "execution_custom_data" ADD COLUMN "from_start" boolean NOT NULL DEFAULT false;
